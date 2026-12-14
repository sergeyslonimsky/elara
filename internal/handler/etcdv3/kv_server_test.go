package etcdv3_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

// fakeKVUsecase stands in for usecase/config.Service — the KVUsecase surface,
// not a repository, despite what the KV path's storage-shaped method names
// suggest.
//
// Range/Put/DeleteRange are backed by a real in-memory store so the handler's
// wire shaping can be asserted end-to-end. Txn deliberately is NOT: evaluating
// the guard, choosing a branch and ordering notifications against the commit
// live in the usecase and are tested there
// (usecase/config/service_txn_test.go). Re-implementing that here would assert
// the fake rather than the handler, so Txn only records the converted input and
// replays a scripted result — which is exactly the handler's own contract:
// proto→DTO conversion, authorization, DTO→proto conversion.
type fakeKVUsecase struct {
	mu    sync.Mutex
	pairs map[string]*domain.KVPair // key: ns+"\x00"+path
	rev   int64

	// injection hooks for error paths
	rangeErr   error
	putErr     error
	deleteErr  error
	currentErr error

	// Txn recorder/replayer.
	txnCalls  []configuc.KVTxnInput
	txnResult configuc.KVTxnResult
	txnErr    error

	// Compact recorder/replayer: the revisions asked for, and the error to
	// answer with (nil answers rev).
	compactCalls []int64
	compactErr   error
}

func newFakeKVUsecase() *fakeKVUsecase {
	return &fakeKVUsecase{pairs: make(map[string]*domain.KVPair)}
}

func (f *fakeKVUsecase) Compact(_ context.Context, revision int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.compactCalls = append(f.compactCalls, revision)

	if f.compactErr != nil {
		return 0, f.compactErr
	}

	return f.rev, nil
}

func (f *fakeKVUsecase) CurrentRevisionValue(_ context.Context) (int64, error) {
	if f.currentErr != nil {
		return 0, f.currentErr
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.rev, nil
}

func (f *fakeKVUsecase) RangeKVs(
	_ context.Context,
	kr domain.KeyRange,
	opts configuc.KVRangeOpts,
) ([]*domain.KVPair, bool, error) {
	if f.rangeErr != nil {
		return nil, false, f.rangeErr
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	var results []*domain.KVPair

	for _, k := range f.matchKeys(kr) {
		clone := *f.pairs[k]
		if opts.KeysOnly {
			clone.Value = nil
		}

		results = append(results, &clone)
	}

	sortByKey(results)

	more := false
	if opts.Limit > 0 && int64(len(results)) > opts.Limit {
		results = results[:opts.Limit]
		more = true
	}

	return results, more, nil
}

func (f *fakeKVUsecase) RangeQuery(
	ctx context.Context,
	kr domain.KeyRange,
	opts configuc.KVRangeOpts,
) (configuc.KVRangeResult, error) {
	results, more, err := f.RangeKVs(ctx, kr, opts)
	if err != nil {
		return configuc.KVRangeResult{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.currentErr != nil {
		return configuc.KVRangeResult{}, f.currentErr
	}

	count := int64(len(results))
	if more && opts.TotalCount {
		count = int64(len(f.matchKeys(kr)))
	}

	return configuc.KVRangeResult{KVs: results, Revision: f.rev, More: more, Count: count}, nil
}

func (f *fakeKVUsecase) PutKey(_ context.Context, op configuc.KVPutOp) (*domain.KVPair, int64, error) {
	if f.putErr != nil {
		return nil, 0, f.putErr
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	k := f.key(op.Namespace, op.Path)
	prev := f.pairs[k]

	value := op.Value
	if op.IgnoreValue {
		if prev == nil {
			return nil, 0, domain.ErrKeyNotFound
		}

		value = prev.Value
	}

	f.rev++

	valCopy := make([]byte, len(value))
	copy(valCopy, value)

	ref := domain.KeyRef{Namespace: op.Namespace, Path: op.Path}
	f.pairs[k] = domain.KVPairAfterPut(prev, ref, valCopy, op.Lease.Resolve(prev), f.rev)

	if prev == nil {
		return nil, f.rev, nil
	}

	// Return a copy so callers cannot mutate our internal state.
	prevCopy := *prev

	return &prevCopy, f.rev, nil
}

func (f *fakeKVUsecase) DeleteRangeKeys(
	_ context.Context,
	kr domain.KeyRange,
	returnPrev bool,
) ([]*domain.KVPair, int64, error) {
	if f.deleteErr != nil {
		return nil, 0, f.deleteErr
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	keysToDelete := f.matchKeys(kr)

	if len(keysToDelete) == 0 {
		return nil, 0, nil
	}

	f.rev++

	var deleted []*domain.KVPair

	for _, k := range keysToDelete {
		kv := f.pairs[k]
		delete(f.pairs, k)

		if returnPrev {
			kvCopy := *kv
			deleted = append(deleted, &kvCopy)
		} else {
			deleted = append(deleted, &domain.KVPair{Namespace: kv.Namespace, Path: kv.Path})
		}
	}

	sortByKey(deleted)

	return deleted, f.rev, nil
}

func (f *fakeKVUsecase) Txn(
	_ context.Context,
	in configuc.KVTxnInput,
) (configuc.KVTxnResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.txnCalls = append(f.txnCalls, in)

	if f.txnErr != nil {
		return configuc.KVTxnResult{}, f.txnErr
	}

	return f.txnResult, nil
}

// lastTxnInput returns the single KVTxnInput the handler converted, failing the
// test if the usecase was not called exactly once.
func (f *fakeKVUsecase) lastTxnInput(t *testing.T) configuc.KVTxnInput {
	t.Helper()

	f.mu.Lock()
	defer f.mu.Unlock()

	require.Len(t, f.txnCalls, 1, "usecase.Txn called exactly once")

	return f.txnCalls[0]
}

func (f *fakeKVUsecase) txnCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.txnCalls)
}

func (f *fakeKVUsecase) key(ns, path string) string { return ns + "\x00" + path }

// matchKeys returns the map keys of the pairs kr contains, in etcd key order
// as the store answers. Centralises the range-match logic so RangeQuery and
// DeleteRangeKeys don't each re-implement it.
func (f *fakeKVUsecase) matchKeys(kr domain.KeyRange) []string {
	keys := make([]string, 0, len(f.pairs))

	for k, kv := range f.pairs {
		if kr.Contains(domain.KeyRef{Namespace: kv.Namespace, Path: kv.Path}) {
			keys = append(keys, k)
		}
	}

	return keys
}

func etcdKey(kv *domain.KVPair) string {
	return string(domain.EncodeKey(domain.KeyRef{Namespace: kv.Namespace, Path: kv.Path}))
}

func sortByKey(kvs []*domain.KVPair) {
	for i := 1; i < len(kvs); i++ {
		for j := i; j > 0; j-- {
			if etcdKey(kvs[j]) < etcdKey(kvs[j-1]) {
				kvs[j], kvs[j-1] = kvs[j-1], kvs[j]
			} else {
				break
			}
		}
	}
}

// -----------------------------------------------------------------------------
// Put / Range / DeleteRange / Compact
// -----------------------------------------------------------------------------

func TestKVServer_Put_CreatesNewKey(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())

	resp, err := s.Put(t.Context(), &etcdserverpb.PutRequest{
		Key:   []byte("/default/foo.json"),
		Value: []byte("hello"),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), resp.GetHeader().GetRevision())
	assert.Nil(t, resp.GetPrevKv())
}

func TestKVServer_Put_UpdatesExistingKey_WithPrevKv(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	_, err := s.Put(ctx, &etcdserverpb.PutRequest{
		Key: []byte("/default/foo"), Value: []byte("v1"),
	})
	require.NoError(t, err)

	resp, err := s.Put(ctx, &etcdserverpb.PutRequest{
		Key: []byte("/default/foo"), Value: []byte("v2"), PrevKv: true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), resp.GetHeader().GetRevision())
	require.NotNil(t, resp.GetPrevKv())
	assert.Equal(t, []byte("v1"), resp.GetPrevKv().GetValue())
	assert.Equal(t, int64(1), resp.GetPrevKv().GetVersion())
}

func TestKVServer_Put_InvalidKey(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())

	_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{Key: []byte("bad")})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestKVServer_Put_IgnoreFlags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// seed is written first when set.
		seed *etcdserverpb.PutRequest
		req  *etcdserverpb.PutRequest
		// errIs is the etcd error the put fails with; nil means it succeeds.
		errIs     error
		wantValue []byte
		wantLease int64
	}{
		{
			name:      "ignore_value keeps the value and applies the lease",
			seed:      &etcdserverpb.PutRequest{Key: []byte("/ns/x"), Value: []byte("v1"), Lease: 5},
			req:       &etcdserverpb.PutRequest{Key: []byte("/ns/x"), IgnoreValue: true, Lease: 6, PrevKv: true},
			wantValue: []byte("v1"),
			wantLease: 6,
		},
		{
			name:      "ignore_value with ignore_lease rewrites the key unchanged",
			seed:      &etcdserverpb.PutRequest{Key: []byte("/ns/x"), Value: []byte("v1"), Lease: 5},
			req:       &etcdserverpb.PutRequest{Key: []byte("/ns/x"), IgnoreValue: true, IgnoreLease: true},
			wantValue: []byte("v1"),
			wantLease: 5,
		},
		{
			name:  "ignore_value on a missing key",
			req:   &etcdserverpb.PutRequest{Key: []byte("/ns/x"), IgnoreValue: true},
			errIs: rpctypes.ErrGRPCKeyNotFound,
		},
		{
			name:  "ignore_value with a value",
			req:   &etcdserverpb.PutRequest{Key: []byte("/ns/x"), Value: []byte("v"), IgnoreValue: true},
			errIs: rpctypes.ErrGRPCValueProvided,
		},
		{
			name:  "ignore_lease with a lease",
			req:   &etcdserverpb.PutRequest{Key: []byte("/ns/x"), Value: []byte("v"), Lease: 5, IgnoreLease: true},
			errIs: rpctypes.ErrGRPCLeaseProvided,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())

			if tt.seed != nil {
				_, err := s.Put(t.Context(), tt.seed)
				require.NoError(t, err)
			}

			resp, err := s.Put(t.Context(), tt.req)
			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)

			if tt.req.GetPrevKv() {
				assert.Equal(t, tt.seed.GetValue(), resp.GetPrevKv().GetValue())
			}

			got, err := s.Range(t.Context(), &etcdserverpb.RangeRequest{Key: tt.req.GetKey()})
			require.NoError(t, err)
			require.Len(t, got.GetKvs(), 1)
			assert.Equal(t, tt.wantValue, got.GetKvs()[0].GetValue())
			assert.Equal(t, tt.wantLease, got.GetKvs()[0].GetLease())
			assert.Equal(t, int64(2), got.GetKvs()[0].GetVersion(), "an ignore_value put is a normal write")
		})
	}
}

func TestKVServer_Put_UsecaseError(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.putErr = errors.New("boom")
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{
		Key: []byte("/ns/x"), Value: []byte("v"),
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestKVServer_Put_LeaseErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		putErr error
	}{
		{name: "unknown lease", putErr: fmt.Errorf("lease 7: %w", domain.ErrLeaseNotFound)},
		{name: "expired lease awaiting the sweep", putErr: fmt.Errorf("lease 7: %w", domain.ErrLeaseExpired)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			uc.putErr = tt.putErr
			s := etcdv3.NewKVServer(uc, testAuthz())

			_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{
				Key: []byte("/ns/x"), Value: []byte("v"), Lease: 7,
			})
			require.ErrorIs(t, err, rpctypes.ErrGRPCLeaseNotFound)
		})
	}
}

func TestKVServer_Range_SingleKey(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	_, err := s.Put(ctx, &etcdserverpb.PutRequest{
		Key: []byte("/default/foo"), Value: []byte("v1"),
	})
	require.NoError(t, err)

	resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{
		Key: []byte("/default/foo"),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), resp.GetCount())
	require.Len(t, resp.GetKvs(), 1)
	assert.Equal(t, []byte("/default/foo"), resp.GetKvs()[0].GetKey())
	assert.Equal(t, []byte("v1"), resp.GetKvs()[0].GetValue())
}

func TestKVServer_Range_Prefix(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	for _, k := range []string{"/default/a", "/default/b", "/default/c", "/prod/x"} {
		_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
		require.NoError(t, err)
	}

	// Prefix /default/ → rangeEnd increments last byte
	resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{
		Key:      []byte("/default/"),
		RangeEnd: []byte("/default0"),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), resp.GetCount())
	assert.Len(t, resp.GetKvs(), 3)
}

func TestKVServer_Range_Limit_ReportsMore(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	for _, k := range []string{"/ns/a", "/ns/b", "/ns/c"} {
		_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
		require.NoError(t, err)
	}

	resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{
		Key:      []byte("/ns/"),
		RangeEnd: []byte("/ns0"),
		Limit:    2,
	})
	require.NoError(t, err)
	assert.Len(t, resp.GetKvs(), 2)
	assert.True(t, resp.GetMore(), "More should be true when results truncated")
}

// TestKVServer_Range_CountAndMore pins etcd's count and more: count is every
// key of the range before the limit and the revision filters, more is whether
// the keys the filters leave go past the limit. The keys are /ns/a (rev 1),
// /ns/b (rev 2) and /ns/c (rev 3).
func TestKVServer_Range_CountAndMore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		req       *etcdserverpb.RangeRequest
		wantKeys  []string
		wantCount int64
		wantMore  bool
	}{
		{
			name:      "limit counts the whole range",
			req:       &etcdserverpb.RangeRequest{Limit: 2},
			wantKeys:  []string{"/ns/a", "/ns/b"},
			wantCount: 3,
			wantMore:  true,
		},
		{
			name:      "count only with a limit counts the range and never reports more",
			req:       &etcdserverpb.RangeRequest{Limit: 1, CountOnly: true},
			wantCount: 3,
		},
		{
			name:      "a revision filter does not lower the count",
			req:       &etcdserverpb.RangeRequest{MinModRevision: 2},
			wantKeys:  []string{"/ns/b", "/ns/c"},
			wantCount: 3,
		},
		{
			name:      "more is relative to the keys the filter leaves",
			req:       &etcdserverpb.RangeRequest{MaxCreateRevision: 2, Limit: 2},
			wantKeys:  []string{"/ns/a", "/ns/b"},
			wantCount: 3,
		},
		{
			name:      "a filter and a limit that cuts what it leaves",
			req:       &etcdserverpb.RangeRequest{MinCreateRevision: 2, Limit: 1},
			wantKeys:  []string{"/ns/b"},
			wantCount: 3,
			wantMore:  true,
		},
		{
			name: "sorted and limited counts the whole range",
			req: &etcdserverpb.RangeRequest{
				Limit:      1,
				SortOrder:  etcdserverpb.RangeRequest_DESCEND,
				SortTarget: etcdserverpb.RangeRequest_CREATE,
			},
			wantKeys:  []string{"/ns/c"},
			wantCount: 3,
			wantMore:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
			ctx := t.Context()

			for _, k := range []string{"/ns/a", "/ns/b", "/ns/c"} {
				_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
				require.NoError(t, err)
			}

			tt.req.Key, tt.req.RangeEnd = []byte("/ns/"), []byte("/ns0")

			resp, err := s.Range(ctx, tt.req)
			require.NoError(t, err)

			var keys []string
			for _, kv := range resp.GetKvs() {
				keys = append(keys, string(kv.GetKey()))
			}

			assert.Equal(t, tt.wantKeys, keys)
			assert.Equal(t, tt.wantCount, resp.GetCount())
			assert.Equal(t, tt.wantMore, resp.GetMore())
		})
	}
}

func TestKVServer_Range_CountOnly(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	for _, k := range []string{"/ns/a", "/ns/b"} {
		_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
		require.NoError(t, err)
	}

	resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{
		Key: []byte("/ns/"), RangeEnd: []byte("/ns0"), CountOnly: true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), resp.GetCount())
	assert.Empty(t, resp.GetKvs())
}

func TestKVServer_Range_KeysOnly(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte("/ns/a"), Value: []byte("v1")})
	require.NoError(t, err)

	resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{
		Key: []byte("/ns/a"), KeysOnly: true,
	})
	require.NoError(t, err)
	require.Len(t, resp.GetKvs(), 1)
	assert.Empty(t, resp.GetKvs()[0].GetValue(), "KeysOnly must strip Value")
}

// TestKVServer_Range_KeysOnlySortByValue: a keys-only range sorted by value is
// sorted by the stored values, which the response then leaves out, as in etcd.
func TestKVServer_Range_KeysOnlySortByValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		order    etcdserverpb.RangeRequest_SortOrder
		limit    int64
		wantKeys []string
		wantMore bool
	}{
		{
			name:     "descending with a limit",
			order:    etcdserverpb.RangeRequest_DESCEND,
			limit:    2,
			wantKeys: []string{"/ns/a", "/ns/c"},
			wantMore: true,
		},
		{
			name:     "ascending without a limit",
			order:    etcdserverpb.RangeRequest_ASCEND,
			wantKeys: []string{"/ns/b", "/ns/c", "/ns/a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
			ctx := t.Context()

			for k, v := range map[string]string{"/ns/a": "3", "/ns/b": "1", "/ns/c": "2"} {
				_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte(v)})
				require.NoError(t, err)
			}

			resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{
				Key:        []byte("/ns/"),
				RangeEnd:   []byte("/ns0"),
				KeysOnly:   true,
				Limit:      tt.limit,
				SortOrder:  tt.order,
				SortTarget: etcdserverpb.RangeRequest_VALUE,
			})
			require.NoError(t, err)

			var keys []string
			for _, kv := range resp.GetKvs() {
				keys = append(keys, string(kv.GetKey()))
				assert.Empty(t, kv.GetValue(), "keys_only must strip the value after sorting")
			}

			assert.Equal(t, tt.wantKeys, keys)
			assert.Equal(t, tt.wantMore, resp.GetMore())
			assert.Equal(t, int64(3), resp.GetCount())
		})
	}
}

func TestKVServer_Range_Sort_Descend(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	for _, k := range []string{"/ns/a", "/ns/b", "/ns/c"} {
		_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
		require.NoError(t, err)
	}

	resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{
		Key: []byte("/ns/"), RangeEnd: []byte("/ns0"),
		SortOrder: etcdserverpb.RangeRequest_DESCEND, SortTarget: etcdserverpb.RangeRequest_KEY,
	})
	require.NoError(t, err)
	require.Len(t, resp.GetKvs(), 3)
	assert.Equal(t, []byte("/ns/c"), resp.GetKvs()[0].GetKey())
	assert.Equal(t, []byte("/ns/a"), resp.GetKvs()[2].GetKey())
}

func TestKVServer_Range_InvalidKey(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())

	_, err := s.Range(t.Context(), &etcdserverpb.RangeRequest{Key: []byte("bad")})
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestKVServer_Range_UsecaseError(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.rangeErr = errors.New("boom")
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.Range(t.Context(), &etcdserverpb.RangeRequest{Key: []byte("/ns/x")})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.Contains(t, status.Convert(err).Message(), "boom")
}

func TestKVServer_DeleteRange_SingleKey(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte("/ns/x"), Value: []byte("v")})
	require.NoError(t, err)

	resp, err := s.DeleteRange(ctx, &etcdserverpb.DeleteRangeRequest{
		Key: []byte("/ns/x"), PrevKv: true,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), resp.GetDeleted())
	require.Len(t, resp.GetPrevKvs(), 1)
	assert.Equal(t, []byte("v"), resp.GetPrevKvs()[0].GetValue())
	assert.Equal(t, int64(2), resp.GetHeader().GetRevision())
}

func TestKVServer_DeleteRange_Nothing_ReturnsCurrentRev(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.rev = 7
	s := etcdv3.NewKVServer(uc, testAuthz())

	resp, err := s.DeleteRange(t.Context(), &etcdserverpb.DeleteRangeRequest{
		Key: []byte("/ns/missing"),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), resp.GetDeleted())
	assert.Equal(t, int64(7), resp.GetHeader().GetRevision())
}

func TestKVServer_DeleteRange_Prefix(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())
	ctx := t.Context()

	for _, k := range []string{"/ns/a", "/ns/b", "/other/c"} {
		_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
		require.NoError(t, err)
	}

	resp, err := s.DeleteRange(ctx, &etcdserverpb.DeleteRangeRequest{
		Key: []byte("/ns/"), RangeEnd: []byte("/ns0"),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), resp.GetDeleted())
}

func TestKVServer_DeleteRange_InvalidKey(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(newFakeKVUsecase(), testAuthz())

	_, err := s.DeleteRange(
		t.Context(),
		&etcdserverpb.DeleteRangeRequest{Key: []byte("bad")},
	)
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestKVServer_DeleteRange_CurrentRevError(t *testing.T) {
	t.Parallel()

	// When no keys match AND CurrentRevisionValue errors, DeleteRange returns Internal.
	uc := newFakeKVUsecase()
	uc.currentErr = errors.New("boom")
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.DeleteRange(
		t.Context(),
		&etcdserverpb.DeleteRangeRequest{Key: []byte("/ns/x")},
	)
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestKVServer_DeleteRange_UsecaseError(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.deleteErr = errors.New("boom")
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.DeleteRange(
		t.Context(),
		&etcdserverpb.DeleteRangeRequest{Key: []byte("/ns/x")},
	)
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestKVServer_Range_CurrentRevError(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.currentErr = errors.New("boom")
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.Range(t.Context(), &etcdserverpb.RangeRequest{Key: []byte("/ns/x")})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
}

func TestKVServer_Compact(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		physical   bool
		compactErr error
		errIs      error
		errCode    codes.Code
		wantErr    string
		want       int64
	}{
		{name: "valid revision answers the current revision", want: 42},
		{name: "physical gets the same answer", physical: true, want: 42},
		{
			name:       "future revision maps to etcd's future-revision error",
			compactErr: fmt.Errorf("compact at 50, current 42: %w", domain.ErrFutureRevision),
			errIs:      rpctypes.ErrGRPCFutureRev,
		},
		{
			name:       "compacted revision maps to etcd's compacted error",
			compactErr: fmt.Errorf("compact at 10, compacted 20: %w", domain.ErrRevisionUnavailable),
			errIs:      rpctypes.ErrGRPCCompacted,
		},
		{
			name:       "compacted revision with physical maps the same way",
			physical:   true,
			compactErr: fmt.Errorf("compact at 10, compacted 20: %w", domain.ErrRevisionUnavailable),
			errIs:      rpctypes.ErrGRPCCompacted,
		},
		{
			name:       "any other error is internal",
			compactErr: errors.New("bounds unavailable"),
			errCode:    codes.Internal,
			wantErr:    "compact: bounds unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			uc.rev = 42
			uc.compactErr = tt.compactErr
			s := etcdv3.NewKVServer(uc, testAuthz())

			resp, err := s.Compact(t.Context(), &etcdserverpb.CompactionRequest{Revision: 10, Physical: tt.physical})

			assert.Equal(t, []int64{10}, uc.compactCalls, "the requested revision reaches the usecase")

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			if tt.wantErr != "" {
				assert.Equal(t, tt.errCode, status.Code(err))
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, resp.GetHeader().GetRevision())
		})
	}
}

// -----------------------------------------------------------------------------
// Txn — proto→DTO conversion
// -----------------------------------------------------------------------------

func TestKVServer_Txn_ConvertsRequest(t *testing.T) {
	t.Parallel()

	nsKey := domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})

	tests := []struct {
		name string
		req  *etcdserverpb.TxnRequest
		want configuc.KVTxnInput
	}{
		{
			name: "create-if-absent compare",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:         []byte("/ns/k"),
					Target:      etcdserverpb.Compare_CREATE,
					Result:      etcdserverpb.Compare_EQUAL,
					TargetUnion: &etcdserverpb.Compare_CreateRevision{CreateRevision: 0},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{{
					Range:        nsKey,
					Target:       configuc.KVCompareCreateRevision,
					Result:       configuc.KVCompareEqual,
					WantRevision: 0,
				}},
				Success: []configuc.KVOp{},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "mod-revision compare carries the revision, not the value",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:         []byte("/ns/k"),
					Target:      etcdserverpb.Compare_MOD,
					Result:      etcdserverpb.Compare_GREATER,
					TargetUnion: &etcdserverpb.Compare_ModRevision{ModRevision: 12},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{{
					Range:        nsKey,
					Target:       configuc.KVCompareModRevision,
					Result:       configuc.KVCompareGreater,
					WantRevision: 12,
				}},
				Success: []configuc.KVOp{},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "version compare over a range",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:         []byte("/ns/"),
					RangeEnd:    []byte("/ns0"),
					Target:      etcdserverpb.Compare_VERSION,
					Result:      etcdserverpb.Compare_LESS,
					TargetUnion: &etcdserverpb.Compare_Version{Version: 3},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{{
					Range:        domaintest.NamespaceKeyRange("ns"),
					Target:       configuc.KVCompareVersion,
					Result:       configuc.KVCompareLess,
					WantRevision: 3,
				}},
				Success: []configuc.KVOp{},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "value compare carries the value, not a revision",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:         []byte("/ns/k"),
					Target:      etcdserverpb.Compare_VALUE,
					Result:      etcdserverpb.Compare_NOT_EQUAL,
					TargetUnion: &etcdserverpb.Compare_Value{Value: []byte("held")},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{{
					Range:     nsKey,
					Target:    configuc.KVCompareValue,
					Result:    configuc.KVCompareNotEqual,
					WantValue: []byte("held"),
				}},
				Success: []configuc.KVOp{},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "lease compare carries the wanted lease",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:         []byte("/ns/k"),
					Target:      etcdserverpb.Compare_LEASE,
					Result:      etcdserverpb.Compare_EQUAL,
					TargetUnion: &etcdserverpb.Compare_Lease{Lease: 7},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{{
					Range:     nsKey,
					Target:    configuc.KVCompareLease,
					Result:    configuc.KVCompareEqual,
					WantLease: 7,
				}},
				Success: []configuc.KVOp{},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "unrecognised compare target and result both map to zero",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:    []byte("/ns/k"),
					Target: etcdserverpb.Compare_CompareTarget(99),
					Result: etcdserverpb.Compare_CompareResult(99),
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{{
					Range:  nsKey,
					Target: 0,
					Result: 0,
				}},
				Success: []configuc.KVOp{},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "put op splits the key into namespace and path",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestPut{
						RequestPut: &etcdserverpb.PutRequest{
							Key:   []byte("/prod/svc/api.yaml"),
							Value: []byte("ok"),
						},
					},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{},
				Success: []configuc.KVOp{{
					Kind: configuc.KVOpPut,
					Put: &configuc.KVPutOp{
						Namespace: "prod",
						Path:      "/svc/api.yaml",
						Value:     []byte("ok"),
					},
				}},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "range op carries the range options",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestRange{
						RequestRange: &etcdserverpb.RangeRequest{
							Key:      []byte("/ns/a"),
							Limit:    5,
							Revision: 9,
							KeysOnly: true,
						},
					},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{},
				Success: []configuc.KVOp{{
					Kind: configuc.KVOpRange,
					Range: &configuc.KVRangeOp{
						Range: domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/a"}),
						Opts: configuc.KVRangeOpts{
							Limit:      5,
							Revision:   9,
							KeysOnly:   true,
							TotalCount: true,
						},
					},
				}},
				Failure: []configuc.KVOp{},
			},
		},
		{
			name: "delete-range op in the failure branch carries prev_kv",
			req: &etcdserverpb.TxnRequest{
				Failure: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestDeleteRange{
						RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{
							Key:      []byte("/ns/"),
							RangeEnd: []byte{0},
							PrevKv:   true,
						},
					},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{},
				Success: []configuc.KVOp{},
				Failure: []configuc.KVOp{{
					Kind: configuc.KVOpDeleteRange,
					DeleteRange: &configuc.KVDeleteRangeOp{
						Range:      domaintest.KeyRangeFrom(domain.KeyRef{Namespace: "ns", Path: "/"}),
						ReturnPrev: true,
					},
				}},
			},
		},
		{
			name: "nested txn converts recursively",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestTxn{
						RequestTxn: &etcdserverpb.TxnRequest{
							Success: []*etcdserverpb.RequestOp{{
								Request: &etcdserverpb.RequestOp_RequestPut{
									RequestPut: &etcdserverpb.PutRequest{
										Key:   []byte("/ns/nested"),
										Value: []byte("v"),
									},
								},
							}},
						},
					},
				}},
			},
			want: configuc.KVTxnInput{
				Compare: []configuc.KVCompare{},
				Success: []configuc.KVOp{{
					Kind: configuc.KVOpTxn,
					Txn: &configuc.KVTxnInput{
						Compare: []configuc.KVCompare{},
						Success: []configuc.KVOp{{
							Kind: configuc.KVOpPut,
							Put: &configuc.KVPutOp{
								Namespace: "ns",
								Path:      "/nested",
								Value:     []byte("v"),
							},
						}},
						Failure: []configuc.KVOp{},
					},
				}},
				Failure: []configuc.KVOp{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			// The branch that runs must have as many results as it has
			// requests; every case above has at most one op per branch.
			uc.txnResult = configuc.KVTxnResult{
				Succeeded: true,
				Revision:  1,
				Responses: txnResultsFor(tt.req.GetSuccess()),
			}
			s := etcdv3.NewKVServer(uc, testAuthz())

			_, err := s.Txn(t.Context(), tt.req)
			require.NoError(t, err)

			assert.Equal(t, tt.want, uc.lastTxnInput(t))
		})
	}
}

// txnResultsFor builds the minimum set of results the response converter needs
// for the given requests — one per op, with the matching pointer populated.
func txnResultsFor(ops []*etcdserverpb.RequestOp) []configuc.KVOpResult {
	results := make([]configuc.KVOpResult, 0, len(ops))

	for _, op := range ops {
		switch op.GetRequest().(type) {
		case *etcdserverpb.RequestOp_RequestRange:
			results = append(results, configuc.KVOpResult{
				Kind:  configuc.KVOpRange,
				Range: &configuc.KVRangeResult{},
			})
		case *etcdserverpb.RequestOp_RequestPut:
			results = append(results, configuc.KVOpResult{
				Kind: configuc.KVOpPut,
				Put:  &configuc.KVPutResult{},
			})
		case *etcdserverpb.RequestOp_RequestDeleteRange:
			results = append(results, configuc.KVOpResult{
				Kind:        configuc.KVOpDeleteRange,
				DeleteRange: &configuc.KVDeleteRangeResult{},
			})
		case *etcdserverpb.RequestOp_RequestTxn:
			results = append(results, configuc.KVOpResult{
				Kind: configuc.KVOpTxn,
				Txn:  &configuc.KVTxnResult{Responses: []configuc.KVOpResult{}},
			})
		}
	}

	return results
}

func TestKVServer_Txn_RejectsInvalidRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		req      *etcdserverpb.TxnRequest
		wantCode codes.Code
	}{
		{
			name: "compare key is not /namespace/path",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{Key: []byte("bad")}},
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "compare range end is not /namespace/path",
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key: []byte("/ns/a"), RangeEnd: []byte("//x"),
				}},
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "put key is not /namespace/path",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestPut{
						RequestPut: &etcdserverpb.PutRequest{Key: []byte("bad")},
					},
				}},
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "range key is not /namespace/path",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestRange{
						RequestRange: &etcdserverpb.RangeRequest{Key: []byte("bad")},
					},
				}},
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "delete-range key is not /namespace/path",
			req: &etcdserverpb.TxnRequest{
				Failure: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestDeleteRange{
						RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{Key: []byte("bad")},
					},
				}},
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "op with no request set",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{Request: nil}},
			},
			wantCode: codes.InvalidArgument,
		},
		{
			// Rejected during conversion, exactly as a standalone Put is.
			name: "ignore_value with a value inside a txn put",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestPut{
						RequestPut: &etcdserverpb.PutRequest{
							Key: []byte("/ns/x"), Value: []byte("v"), IgnoreValue: true,
						},
					},
				}},
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "invalid op nested inside a nested txn",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestTxn{
						RequestTxn: &etcdserverpb.TxnRequest{
							Success: []*etcdserverpb.RequestOp{{
								Request: &etcdserverpb.RequestOp_RequestPut{
									RequestPut: &etcdserverpb.PutRequest{Key: []byte("bad")},
								},
							}},
						},
					},
				}},
			},
			wantCode: codes.InvalidArgument,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			s := etcdv3.NewKVServer(uc, testAuthz())

			_, err := s.Txn(t.Context(), tt.req)
			require.Error(t, err)
			assert.Equal(t, tt.wantCode, status.Code(err))
			assert.Equal(t, 0, uc.txnCallCount(), "a rejected request never reaches the usecase")
		})
	}
}

// -----------------------------------------------------------------------------
// Txn — authorization
// -----------------------------------------------------------------------------

func TestKVServer_Txn_PermissionDenied(t *testing.T) {
	t.Parallel()

	writerOnAllowed := scoped([]string{"allowed"}, domain.RoleWriter)
	// Both bounds of a→c are in scope, but namespaces between them are not.
	writerOnBounds := scoped([]string{"a", "c"}, domain.RoleWriter)

	gapRangeOp := func(key, rangeEnd string) *etcdserverpb.RequestOp {
		return &etcdserverpb.RequestOp{
			Request: &etcdserverpb.RequestOp_RequestRange{
				RequestRange: &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
			},
		}
	}

	gapDeleteOp := func(key, rangeEnd string) *etcdserverpb.RequestOp {
		return &etcdserverpb.RequestOp{
			Request: &etcdserverpb.RequestOp_RequestDeleteRange{
				RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{
					Key: []byte(key), RangeEnd: []byte(rangeEnd),
				},
			},
		}
	}

	holdingCompare := []*etcdserverpb.Compare{{
		Key:         []byte("/allowed/k"),
		Target:      etcdserverpb.Compare_CREATE,
		Result:      etcdserverpb.Compare_EQUAL,
		TargetUnion: &etcdserverpb.Compare_CreateRevision{CreateRevision: 0},
	}}

	putOp := func(key string) *etcdserverpb.RequestOp {
		return &etcdserverpb.RequestOp{
			Request: &etcdserverpb.RequestOp_RequestPut{
				RequestPut: &etcdserverpb.PutRequest{Key: []byte(key), Value: []byte("v")},
			},
		}
	}

	tests := []struct {
		name   string
		claims *domain.Principal
		req    *etcdserverpb.TxnRequest
	}{
		{
			// The branch is not known until the compares run inside the
			// transaction, so both are authorized up front — as etcd does. A
			// forbidden write in the branch that would NOT have run still
			// rejects the request.
			name:   "failure branch writes to a forbidden namespace",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Compare: holdingCompare,
				Success: []*etcdserverpb.RequestOp{putOp("/allowed/k")},
				Failure: []*etcdserverpb.RequestOp{putOp("/denied/k")},
			},
		},
		{
			name:   "success branch writes to a forbidden namespace",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Compare: holdingCompare,
				Success: []*etcdserverpb.RequestOp{putOp("/denied/k")},
			},
		},
		{
			name:   "compare reads a forbidden namespace",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:    []byte("/denied/k"),
					Target: etcdserverpb.Compare_CREATE,
					Result: etcdserverpb.Compare_EQUAL,
				}},
			},
		},
		{
			name:   "range op reads a forbidden namespace",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestRange{
						RequestRange: &etcdserverpb.RangeRequest{Key: []byte("/denied/k")},
					},
				}},
			},
		},
		{
			name:   "delete-range op writes to a forbidden namespace",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Failure: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestDeleteRange{
						RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{
							Key: []byte("/denied/k"),
						},
					},
				}},
			},
		},
		{
			name:   "nested txn writes to a forbidden namespace",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestTxn{
						RequestTxn: &etcdserverpb.TxnRequest{
							Success: []*etcdserverpb.RequestOp{putOp("/denied/k")},
						},
					},
				}},
			},
		},
		{
			name:   "reader role cannot write to a namespace it can read",
			claims: scoped([]string{"allowed"}, domain.RoleReader),
			req: &etcdserverpb.TxnRequest{
				Compare: holdingCompare,
				Success: []*etcdserverpb.RequestOp{putOp("/allowed/k")},
			},
		},
		{
			name:   "compare over a multi-namespace range",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:      []byte("/allowed/"),
					RangeEnd: []byte{0},
					Target:   etcdserverpb.Compare_CREATE,
					Result:   etcdserverpb.Compare_EQUAL,
				}},
			},
		},
		{
			name:   "range op over a multi-namespace range",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestRange{
						RequestRange: &etcdserverpb.RangeRequest{
							Key:      []byte("/allowed/"),
							RangeEnd: []byte{0},
						},
					},
				}},
			},
		},
		{
			name:   "delete-range op over a multi-namespace range",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Failure: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestDeleteRange{
						RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{
							Key:      []byte("/allowed/a"),
							RangeEnd: []byte("/other/z"),
						},
					},
				}},
			},
		},
		{
			name:   "nested txn range op over a multi-namespace range",
			claims: writerOnAllowed,
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestTxn{
						RequestTxn: &etcdserverpb.TxnRequest{
							Success: []*etcdserverpb.RequestOp{{
								Request: &etcdserverpb.RequestOp_RequestRange{
									RequestRange: &etcdserverpb.RangeRequest{
										Key:      []byte("/allowed"),
										RangeEnd: []byte("/allowed0"),
									},
								},
							}},
						},
					},
				}},
			},
		},
		{
			name:   "compare over a range with both bounds in scope",
			claims: writerOnBounds,
			req: &etcdserverpb.TxnRequest{
				Compare: []*etcdserverpb.Compare{{
					Key:      []byte("/a/x"),
					RangeEnd: []byte("/c/y"),
					Target:   etcdserverpb.Compare_CREATE,
					Result:   etcdserverpb.Compare_EQUAL,
				}},
			},
		},
		{
			name:   "delete-range op over a range with both bounds in scope",
			claims: writerOnBounds,
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{gapDeleteOp("/a/x", "/c/y")},
			},
		},
		{
			name:   "delete-range op over an open-ended range",
			claims: writerOnBounds,
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{gapDeleteOp("/a/x", "\x00")},
			},
		},
		{
			name:   "nested txn range op over a range with both bounds in scope",
			claims: writerOnBounds,
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestTxn{
						RequestTxn: &etcdserverpb.TxnRequest{
							Success: []*etcdserverpb.RequestOp{gapRangeOp("/a/x", "/c/y")},
						},
					},
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			s := etcdv3.NewKVServer(uc, testAuthz())

			ctx := authctx.WithPrincipal(t.Context(), tt.claims)

			_, err := s.Txn(ctx, tt.req)
			require.ErrorIs(t, err, rpctypes.ErrGRPCPermissionDenied)
			assert.Equal(t, 0, uc.txnCallCount(), "a denied request never reaches the usecase")
		})
	}
}

func TestKVServer_Txn_AuthorizedWriteReachesUsecase(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.txnResult = configuc.KVTxnResult{
		Succeeded: true,
		Revision:  4,
		Responses: []configuc.KVOpResult{{
			Kind: configuc.KVOpPut,
			Put:  &configuc.KVPutResult{Revision: 4},
		}},
	}
	s := etcdv3.NewKVServer(uc, testAuthz())

	ctx := authctx.WithPrincipal(
		t.Context(),
		scoped([]string{"allowed"}, domain.RoleWriter),
	)

	resp, err := s.Txn(ctx, &etcdserverpb.TxnRequest{
		Compare: []*etcdserverpb.Compare{{
			Key:         []byte("/allowed/k"),
			Target:      etcdserverpb.Compare_CREATE,
			Result:      etcdserverpb.Compare_EQUAL,
			TargetUnion: &etcdserverpb.Compare_CreateRevision{CreateRevision: 0},
		}},
		Success: []*etcdserverpb.RequestOp{{
			Request: &etcdserverpb.RequestOp_RequestPut{
				RequestPut: &etcdserverpb.PutRequest{
					Key: []byte("/allowed/k"), Value: []byte("v"),
				},
			},
		}},
	})
	require.NoError(t, err)
	assert.True(t, resp.GetSucceeded())
	assert.Equal(t, int64(4), resp.GetHeader().GetRevision())
	assert.Equal(t, 1, uc.txnCallCount())
}

func TestKVServer_Txn_NamespacePrefixRangeOpAllowed(t *testing.T) {
	t.Parallel()

	ops := []*etcdserverpb.RequestOp{{
		Request: &etcdserverpb.RequestOp_RequestRange{
			RequestRange: &etcdserverpb.RangeRequest{
				Key:      []byte("/allowed/"),
				RangeEnd: []byte("/allowed0"),
			},
		},
	}}

	uc := newFakeKVUsecase()
	uc.txnResult = configuc.KVTxnResult{Succeeded: true, Revision: 1, Responses: txnResultsFor(ops)}
	s := etcdv3.NewKVServer(uc, testAuthz())

	ctx := authctx.WithPrincipal(
		t.Context(),
		scoped([]string{"allowed"}, domain.RoleReader),
	)

	_, err := s.Txn(ctx, &etcdserverpb.TxnRequest{Success: ops})
	require.NoError(t, err)
	require.Equal(t, 1, uc.txnCallCount())

	assert.Equal(
		t,
		&configuc.KVRangeOp{
			Range: domaintest.NamespaceKeyRange("allowed"),
			Opts:  configuc.KVRangeOpts{TotalCount: true},
		},
		uc.lastTxnInput(t).Success[0].Range,
	)
}

func TestKVServer_RangeAccess(t *testing.T) {
	t.Parallel()

	seed := []string{"/a/x", "/b/m", "/c/y", "/ns/a", "/ns/b", "/ns-x/a"}

	tests := []struct {
		name      string
		claims    *domain.Principal
		key       []byte
		rangeEnd  []byte
		errIs     error
		wantCount int64
	}{
		{
			name:      "namespace prefix with scoped token",
			claims:    scoped([]string{"ns"}, domain.RoleWriter),
			key:       []byte("/ns/"),
			rangeEnd:  []byte("/ns0"),
			wantCount: 2,
		},
		{
			name:     "DeniedForOpenEndedRangeWithScopedToken",
			claims:   scoped([]string{"ns"}, domain.RoleWriter),
			key:      []byte("/ns/"),
			rangeEnd: []byte{0},
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:     "DeniedForMultiNamespaceRange",
			claims:   scoped([]string{"a", "c"}, domain.RoleWriter),
			key:      []byte("/a/x"),
			rangeEnd: []byte("/c/y"),
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:      "multi-namespace range with wildcard token",
			claims:    scoped([]string{"*"}, domain.RoleWriter),
			key:       []byte("/a/x"),
			rangeEnd:  []byte("/c/y"),
			wantCount: 2,
		},
		{
			name:     "DeniedForBareNamespaceStartWithScopedToken",
			claims:   scoped([]string{"ns"}, domain.RoleWriter),
			key:      []byte("/ns"),
			rangeEnd: []byte("/ns0"),
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:      "open-ended range with auth disabled",
			key:       []byte("/ns/"),
			rangeEnd:  []byte{0},
			wantCount: 2, // /ns/a and /ns/b; /ns-x/a sorts before /ns/ in etcd order
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+"/Range", func(t *testing.T) {
			t.Parallel()

			s, _ := newSeededKVServer(t, seed)
			ctx := authctx.WithPrincipal(t.Context(), tt.claims)

			resp, err := s.Range(ctx, &etcdserverpb.RangeRequest{Key: tt.key, RangeEnd: tt.rangeEnd})

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantCount, resp.GetCount())
		})

		t.Run(tt.name+"/DeleteRange", func(t *testing.T) {
			t.Parallel()

			s, uc := newSeededKVServer(t, seed)
			ctx := authctx.WithPrincipal(t.Context(), tt.claims)

			resp, err := s.DeleteRange(ctx, &etcdserverpb.DeleteRangeRequest{Key: tt.key, RangeEnd: tt.rangeEnd})

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Len(t, uc.pairs, len(seed), "a denied delete removes nothing")

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantCount, resp.GetDeleted())
			assert.Len(t, uc.pairs, len(seed)-int(tt.wantCount))
		})
	}
}

func TestKVServer_DeleteRange_MultiNamespaceRequiresWriter(t *testing.T) {
	t.Parallel()

	seed := []string{"/a/x", "/b/m", "/c/y"}
	wildcardReader := scoped([]string{"*"}, domain.RoleReader)

	tests := []struct {
		name     string
		key      []byte
		rangeEnd []byte
	}{
		{name: "bounded multi-namespace range", key: []byte("/a/x"), rangeEnd: []byte("/c/y")},
		{name: "open-ended range", key: []byte("/a/x"), rangeEnd: []byte{0}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, uc := newSeededKVServer(t, seed)
			ctx := authctx.WithPrincipal(t.Context(), wildcardReader)

			_, err := s.DeleteRange(ctx, &etcdserverpb.DeleteRangeRequest{Key: tt.key, RangeEnd: tt.rangeEnd})
			require.ErrorIs(t, err, rpctypes.ErrGRPCPermissionDenied)
			assert.Len(t, uc.pairs, len(seed), "a denied delete removes nothing")
		})
	}
}

// newSeededKVServer returns a KVServer over a fake usecase holding one pair
// per key in seed, written without claims (auth disabled).
func newSeededKVServer(t *testing.T, seed []string) (*etcdv3.KVServer, *fakeKVUsecase) {
	t.Helper()

	uc := newFakeKVUsecase()
	s := etcdv3.NewKVServer(uc, testAuthz())

	for _, k := range seed {
		_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
		require.NoError(t, err)
	}

	return s, uc
}

// -----------------------------------------------------------------------------
// Txn — DTO→proto conversion
// -----------------------------------------------------------------------------

func TestKVServer_Txn_ConvertsResult(t *testing.T) {
	t.Parallel()

	kv := &domain.KVPair{
		Namespace:      "ns",
		Path:           "/a",
		Value:          []byte("v"),
		CreateRevision: 1,
		ModRevision:    2,
		Version:        2,
	}

	tests := []struct {
		name   string
		req    *etcdserverpb.TxnRequest
		result configuc.KVTxnResult
		assert func(*testing.T, *etcdserverpb.TxnResponse)
	}{
		{
			// buildRangeResponse is shared with the standalone Range RPC, so
			// count-only shaping must apply to a nested range identically.
			name: "count-only range nested in a txn sets Count and drops Kvs",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestRange{
						RequestRange: &etcdserverpb.RangeRequest{
							Key: []byte("/ns/a"), CountOnly: true,
						},
					},
				}},
			},
			result: configuc.KVTxnResult{
				Succeeded: true,
				Revision:  2,
				Responses: []configuc.KVOpResult{{
					Kind:  configuc.KVOpRange,
					Range: &configuc.KVRangeResult{KVs: []*domain.KVPair{kv}, Revision: 2, Count: 1},
				}},
			},
			assert: func(t *testing.T, resp *etcdserverpb.TxnResponse) {
				t.Helper()

				rr, ok := resp.GetResponses()[0].
					GetResponse().(*etcdserverpb.ResponseOp_ResponseRange)
				require.True(t, ok)
				assert.Equal(t, int64(1), rr.ResponseRange.GetCount())
				assert.Nil(t, rr.ResponseRange.GetKvs(), "CountOnly must drop the pairs")
			},
		},
		{
			name: "range nested in a txn is sorted by the request's sort order",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestRange{
						RequestRange: &etcdserverpb.RangeRequest{
							Key:        []byte("/ns/"),
							RangeEnd:   []byte("/ns0"),
							SortOrder:  etcdserverpb.RangeRequest_DESCEND,
							SortTarget: etcdserverpb.RangeRequest_KEY,
						},
					},
				}},
			},
			result: configuc.KVTxnResult{
				Succeeded: true,
				Revision:  3,
				Responses: []configuc.KVOpResult{{
					Kind: configuc.KVOpRange,
					Range: &configuc.KVRangeResult{
						KVs: []*domain.KVPair{
							{Namespace: "ns", Path: "/a"},
							{Namespace: "ns", Path: "/b"},
						},
						Revision: 3,
						More:     true,
					},
				}},
			},
			assert: func(t *testing.T, resp *etcdserverpb.TxnResponse) {
				t.Helper()

				rr, ok := resp.GetResponses()[0].
					GetResponse().(*etcdserverpb.ResponseOp_ResponseRange)
				require.True(t, ok)
				require.Len(t, rr.ResponseRange.GetKvs(), 2)
				assert.Equal(t, []byte("/ns/b"), rr.ResponseRange.GetKvs()[0].GetKey())
				assert.True(t, rr.ResponseRange.GetMore())
			},
		},
		{
			name: "put response carries prev_kv only when asked",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{
					{Request: &etcdserverpb.RequestOp_RequestPut{
						RequestPut: &etcdserverpb.PutRequest{
							Key: []byte("/ns/a"), Value: []byte("v"), PrevKv: true,
						},
					}},
					{Request: &etcdserverpb.RequestOp_RequestPut{
						RequestPut: &etcdserverpb.PutRequest{
							Key: []byte("/ns/b"), Value: []byte("v"),
						},
					}},
				},
			},
			result: configuc.KVTxnResult{
				Succeeded: true,
				Revision:  5,
				Responses: []configuc.KVOpResult{
					{Kind: configuc.KVOpPut, Put: &configuc.KVPutResult{Prev: kv, Revision: 5}},
					{Kind: configuc.KVOpPut, Put: &configuc.KVPutResult{Prev: kv, Revision: 5}},
				},
			},
			assert: func(t *testing.T, resp *etcdserverpb.TxnResponse) {
				t.Helper()

				withPrev, ok := resp.GetResponses()[0].
					GetResponse().(*etcdserverpb.ResponseOp_ResponsePut)
				require.True(t, ok)
				require.NotNil(t, withPrev.ResponsePut.GetPrevKv())
				assert.Equal(t, []byte("/ns/a"), withPrev.ResponsePut.GetPrevKv().GetKey())

				withoutPrev, ok := resp.GetResponses()[1].
					GetResponse().(*etcdserverpb.ResponseOp_ResponsePut)
				require.True(t, ok)
				assert.Nil(t, withoutPrev.ResponsePut.GetPrevKv())
			},
		},
		{
			// Succeeded == false means the results belong to the Failure
			// requests — zipping them against Success would mis-shape them.
			name: "failure branch results are zipped with the failure requests",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestPut{
						RequestPut: &etcdserverpb.PutRequest{Key: []byte("/ns/a")},
					},
				}},
				Failure: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestDeleteRange{
						RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{
							Key: []byte("/ns/a"), PrevKv: true,
						},
					},
				}},
			},
			result: configuc.KVTxnResult{
				Succeeded: false,
				Revision:  6,
				Responses: []configuc.KVOpResult{{
					Kind: configuc.KVOpDeleteRange,
					DeleteRange: &configuc.KVDeleteRangeResult{
						Deleted:  []*domain.KVPair{kv},
						Revision: 6,
					},
				}},
			},
			assert: func(t *testing.T, resp *etcdserverpb.TxnResponse) {
				t.Helper()

				assert.False(t, resp.GetSucceeded())

				dr, ok := resp.GetResponses()[0].
					GetResponse().(*etcdserverpb.ResponseOp_ResponseDeleteRange)
				require.True(t, ok)
				assert.Equal(t, int64(1), dr.ResponseDeleteRange.GetDeleted())
				require.Len(t, dr.ResponseDeleteRange.GetPrevKvs(), 1)
			},
		},
		{
			name: "nested txn result converts recursively with an empty header",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{{
					Request: &etcdserverpb.RequestOp_RequestTxn{
						RequestTxn: &etcdserverpb.TxnRequest{
							Success: []*etcdserverpb.RequestOp{{
								Request: &etcdserverpb.RequestOp_RequestPut{
									RequestPut: &etcdserverpb.PutRequest{Key: []byte("/ns/a")},
								},
							}},
						},
					},
				}},
			},
			result: configuc.KVTxnResult{
				Succeeded: true,
				Revision:  7,
				Responses: []configuc.KVOpResult{{
					Kind: configuc.KVOpTxn,
					Txn: &configuc.KVTxnResult{
						Succeeded: true,
						Revision:  7,
						Responses: []configuc.KVOpResult{{
							Kind: configuc.KVOpPut,
							Put:  &configuc.KVPutResult{Revision: 7},
						}},
					},
				}},
			},
			assert: func(t *testing.T, resp *etcdserverpb.TxnResponse) {
				t.Helper()

				inner, ok := resp.GetResponses()[0].
					GetResponse().(*etcdserverpb.ResponseOp_ResponseTxn)
				require.True(t, ok)
				assert.True(t, inner.ResponseTxn.GetSucceeded())
				require.Len(t, inner.ResponseTxn.GetResponses(), 1)
				// etcd sends a nested txn an empty header; its put keeps one.
				require.NotNil(t, inner.ResponseTxn.GetHeader())
				assert.Zero(t, inner.ResponseTxn.GetHeader().GetRevision())
				assert.Equal(t, int64(7), inner.ResponseTxn.GetResponses()[0].
					GetResponsePut().GetHeader().GetRevision())
				assert.Equal(t, int64(7), resp.GetHeader().GetRevision())
			},
		},
		{
			name:   "empty transaction returns the usecase's revision and no responses",
			req:    &etcdserverpb.TxnRequest{},
			result: configuc.KVTxnResult{Succeeded: true, Revision: 5},
			assert: func(t *testing.T, resp *etcdserverpb.TxnResponse) {
				t.Helper()

				assert.True(t, resp.GetSucceeded())
				assert.Equal(t, int64(5), resp.GetHeader().GetRevision())
				assert.Empty(t, resp.GetResponses())
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			uc.txnResult = tt.result
			s := etcdv3.NewKVServer(uc, testAuthz())

			resp, err := s.Txn(t.Context(), tt.req)
			require.NoError(t, err)

			tt.assert(t, resp)
		})
	}
}

func TestKVServer_Txn_DuplicateKey(t *testing.T) {
	t.Parallel()

	put := func(key string) *etcdserverpb.RequestOp {
		return &etcdserverpb.RequestOp{Request: &etcdserverpb.RequestOp_RequestPut{
			RequestPut: &etcdserverpb.PutRequest{Key: []byte(key), Value: []byte("v")},
		}}
	}
	del := func(key, rangeEnd string) *etcdserverpb.RequestOp {
		return &etcdserverpb.RequestOp{Request: &etcdserverpb.RequestOp_RequestDeleteRange{
			RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
		}}
	}
	nested := func(then, els []*etcdserverpb.RequestOp) *etcdserverpb.RequestOp {
		return &etcdserverpb.RequestOp{Request: &etcdserverpb.RequestOp_RequestTxn{
			RequestTxn: &etcdserverpb.TxnRequest{Success: then, Failure: els},
		}}
	}

	tests := []struct {
		name    string
		req     *etcdserverpb.TxnRequest
		wantDup bool
	}{
		{
			name:    "two puts of one key",
			req:     &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{put("/ns/a"), put("/ns/a")}},
			wantDup: true,
		},
		{
			name:    "a put and a delete of the same key",
			req:     &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{put("/ns/a"), del("/ns/a", "")}},
			wantDup: true,
		},
		{
			name:    "a put inside a deleted range",
			req:     &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{del("/ns/", "/ns0"), put("/ns/a")}},
			wantDup: true,
		},
		{
			name:    "the failure branch is checked too",
			req:     &etcdserverpb.TxnRequest{Failure: []*etcdserverpb.RequestOp{put("/ns/a"), put("/ns/a")}},
			wantDup: true,
		},
		{
			name: "a nested put of a key the outer branch puts",
			req: &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{
				put("/ns/a"), nested([]*etcdserverpb.RequestOp{put("/ns/a")}, nil),
			}},
			wantDup: true,
		},
		{
			name: "a nested put under an outer delete",
			req: &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{
				del("/ns/a", ""), nested(nil, []*etcdserverpb.RequestOp{put("/ns/a")}),
			}},
			wantDup: true,
		},
		{
			name: "two nested transactions putting one key",
			req: &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{
				nested([]*etcdserverpb.RequestOp{put("/ns/a")}, nil),
				nested([]*etcdserverpb.RequestOp{put("/ns/a")}, nil),
			}},
			wantDup: true,
		},
		{
			name: "one key in both branches of a nested transaction",
			req: &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{
				nested([]*etcdserverpb.RequestOp{put("/ns/a")}, []*etcdserverpb.RequestOp{put("/ns/a")}),
			}},
		},
		{
			name: "one key in the success and the failure branch",
			req: &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{put("/ns/a")},
				Failure: []*etcdserverpb.RequestOp{put("/ns/a")},
			},
		},
		{
			name: "a put outside the deleted range",
			req:  &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{del("/ns/a", "/ns/b"), put("/ns/b")}},
		},
		{
			// etcd's interval tree reads the "\x00" bound literally, so a
			// from-key delete never conflicts.
			name: "a from-key delete does not conflict, as in etcd",
			req:  &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{put("/ns/a"), del("/ns/a", "\x00")}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			uc.txnResult = configuc.KVTxnResult{Succeeded: true, Responses: txnResultsFor(tt.req.GetSuccess())}
			s := etcdv3.NewKVServer(uc, testAuthz())

			_, err := s.Txn(t.Context(), tt.req)

			if tt.wantDup {
				require.ErrorIs(t, err, rpctypes.ErrGRPCDuplicateKey)
				assert.Equal(t, 0, uc.txnCallCount(), "nothing may be applied")

				return
			}

			// The fake's canned result need not fit the request: only reaching
			// the usecase matters here.
			require.NotErrorIs(t, err, rpctypes.ErrGRPCDuplicateKey)
			assert.Equal(t, 1, uc.txnCallCount())
		})
	}
}

func TestKVServer_Txn_UsecaseError(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.txnErr = errors.New("boom")
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
		Success: []*etcdserverpb.RequestOp{{
			Request: &etcdserverpb.RequestOp_RequestPut{
				RequestPut: &etcdserverpb.PutRequest{Key: []byte("/ns/a"), Value: []byte("v")},
			},
		}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.Equal(t, "txn: internal error", status.Convert(err).Message(),
		"the cause goes to the log, not to the client")
}

func TestKVServer_Txn_LockedKeyIsFailedPrecondition(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	uc.txnErr = domain.ErrLocked
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
		Success: []*etcdserverpb.RequestOp{{
			Request: &etcdserverpb.RequestOp_RequestPut{
				RequestPut: &etcdserverpb.PutRequest{Key: []byte("/ns/a"), Value: []byte("v")},
			},
		}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func TestKVServer_Txn_ResponseArityMismatch(t *testing.T) {
	t.Parallel()

	// The usecase must return one result per op in the branch it ran. A
	// mismatch would silently mis-shape the wire response, so it is reported
	// rather than zipped over.
	uc := newFakeKVUsecase()
	uc.txnResult = configuc.KVTxnResult{Succeeded: true, Revision: 1}
	s := etcdv3.NewKVServer(uc, testAuthz())

	_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
		Success: []*etcdserverpb.RequestOp{{
			Request: &etcdserverpb.RequestOp_RequestPut{
				RequestPut: &etcdserverpb.PutRequest{Key: []byte("/ns/a"), Value: []byte("v")},
			},
		}},
	})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.Contains(t, status.Convert(err).Message(), "txn response mismatch")
}
