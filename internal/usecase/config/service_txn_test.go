package config_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/usecase/config"
)

// callLog records transaction boundaries and watch notifications in the order
// they happen, which is the only thing that distinguishes "published after the
// commit" from "published during it". gomock can assert that a call happened and
// with what; it cannot assert when.
type callLog struct {
	mu      sync.Mutex
	entries []string
}

func (l *callLog) add(entry string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.entries = append(l.entries, entry)
}

func (l *callLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return slices.Clone(l.entries)
}

// expectLoggedTx makes the transaction manager bracket its callback with begin
// and commit/rollback entries in the log.
//
// The mock cannot flatten a nested WithTx the way the real manager does, so
// PutKey's own boundary shows up as a second begin/commit pair inside the outer
// one. That is visible in the expected logs below and is exactly what the
// pending-events collector has to survive: only the outermost caller flushes.
func expectLoggedTx(m mocks, log *callLog, times int) {
	m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).Times(times).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			log.add("tx begin")

			if err := fn(ctx); err != nil {
				log.add("tx rollback")

				return err
			}

			log.add("tx commit")

			return nil
		},
	)
}

// expectReadTx makes the transaction manager run a read-only Txn's callback,
// bracketing it in the log when one is given. The writable WithTx gets no
// expectation, so a read-only Txn that took the writer path fails on the
// unexpected call.
func expectReadTx(m mocks, log *callLog) {
	m.txm.EXPECT().WithReadTx(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			if log != nil {
				log.add("read tx begin")
				defer log.add("read tx end")
			}

			return fn(ctx)
		},
	)
}

// putOp is the transaction operation the tests below write with.
func putOp(namespace, path, value string) config.KVOp {
	return config.KVOp{
		Kind: config.KVOpPut,
		Put: &config.KVPutOp{
			Namespace: namespace,
			Path:      path,
			Value:     []byte(value),
		},
	}
}

// prodKey is the single key path in namespace "prod".
func prodKey(path string) domain.KeyRange {
	return domaintest.SingleKeyRange(domain.KeyRef{Namespace: "prod", Path: path})
}

// expectPut sets up the full dependency chain one Put inside a transaction
// drives: schema validation, then the repo write.
func expectPut(m mocks, namespace, path, value string, rev int64) {
	m.schemaValidator.EXPECT().
		Validate(gomock.Any(), namespace, path, value, domain.FormatJSON).
		Return(nil)
	m.kv.EXPECT().
		PutKey(gomock.Any(), namespace, path, []byte(value), gomock.Any()).
		Return(nil, rev, nil)
}

func TestService_Txn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    config.KVTxnInput
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     config.KVTxnResult
	}{
		{
			name: "a range at a future revision fails the whole write transaction",
			input: config.KVTxnInput{
				Success: []config.KVOp{
					putOp("prod", "/a.json", "x"),
					{
						Kind: config.KVOpRange,
						Range: &config.KVRangeOp{
							Range: prodKey("/b.json"),
							Opts:  config.KVRangeOpts{Revision: 10},
						},
					},
				},
			},
			mockFunc: func(m mocks) {
				// The bounds are read once, before any op; the range fails that
				// check, so its own read transaction never opens.
				expectPassthroughTx(m, 2)
				m.kv.EXPECT().RevisionBounds(gomock.Any()).Return(domain.RevisionBounds{Current: 5}, nil)
				expectPut(m, "prod", "/a.json", "x", 6)
			},
			errIs:   domain.ErrFutureRevision,
			wantErr: "txn tx: txn range: revision 10, current 5: revision is in the future",
		},
		{
			name: "a range below the compacted revision fails a read-only transaction",
			input: config.KVTxnInput{
				Success: []config.KVOp{{
					Kind: config.KVOpRange,
					Range: &config.KVRangeOp{
						Range: prodKey("/a.json"),
						Opts:  config.KVRangeOpts{Revision: 2},
					},
				}},
			},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9, Compacted: 4}, nil)
			},
			errIs:   domain.ErrRevisionUnavailable,
			wantErr: "range: revision 2, compacted 4: revision is no longer available",
		},
		{
			name: "every compare holds so the success branch runs",
			input: config.KVTxnInput{
				Compare: []config.KVCompare{{
					Range:     prodKey("/lock.json"),
					Target:    config.KVCompareValue,
					Result:    config.KVCompareEqual,
					WantValue: []byte("held"),
				}},
				Success: []config.KVOp{putOp("prod", "/win.json", "yes")},
				Failure: []config.KVOp{putOp("prod", "/lose.json", "no")},
			},
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 2)
				m.kv.EXPECT().
					RangeQuery(
						gomock.Any(), prodKey("/lock.json"),
						int64(0), int64(0), false,
					).
					Return([]*domain.KVPair{{Value: []byte("held")}}, false, nil)
				expectPut(m, "prod", "/win.json", "yes", 12)
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  12,
				Responses: []config.KVOpResult{{
					Kind: config.KVOpPut,
					Put:  &config.KVPutResult{Revision: 12},
				}},
			},
		},
		{
			name: "one failing compare selects the failure branch",
			input: config.KVTxnInput{
				Compare: []config.KVCompare{
					{
						Range:     prodKey("/lock.json"),
						Target:    config.KVCompareValue,
						Result:    config.KVCompareEqual,
						WantValue: []byte("held"),
					},
					{
						Range:        prodKey("/lock.json"),
						Target:       config.KVCompareVersion,
						Result:       config.KVCompareEqual,
						WantRevision: 999,
					},
				},
				Success: []config.KVOp{putOp("prod", "/win.json", "yes")},
				Failure: []config.KVOp{putOp("prod", "/lose.json", "no")},
			},
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 2)
				// Two compares over the same key — the first holds, the second
				// does not, and evaluation stops there.
				m.kv.EXPECT().
					RangeQuery(
						gomock.Any(), prodKey("/lock.json"),
						int64(0), int64(0), false,
					).
					Times(2).
					Return([]*domain.KVPair{{Value: []byte("held"), Version: 1}}, false, nil)
				expectPut(m, "prod", "/lose.json", "no", 13)
			},
			want: config.KVTxnResult{
				Succeeded: false,
				Revision:  13,
				Responses: []config.KVOpResult{{
					Kind: config.KVOpPut,
					Put:  &config.KVPutResult{Revision: 13},
				}},
			},
		},
		{
			// The create-if-absent lock recipe: an empty range makes every
			// revision target compare against 0 and the value target against
			// nil, so Compare(CreateRevision, =, 0) holds.
			name: "absent key makes create-if-absent hold",
			input: config.KVTxnInput{
				Compare: []config.KVCompare{{
					Range:        prodKey("/lock.json"),
					Target:       config.KVCompareCreateRevision,
					Result:       config.KVCompareEqual,
					WantRevision: 0,
				}},
				Success: []config.KVOp{putOp("prod", "/lock.json", "mine")},
			},
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 2)
				m.kv.EXPECT().
					RangeQuery(
						gomock.Any(), prodKey("/lock.json"),
						int64(0), int64(0), false,
					).
					Return(nil, false, nil)
				expectPut(m, "prod", "/lock.json", "mine", 1)
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  1,
				Responses: []config.KVOpResult{{
					Kind: config.KVOpPut,
					Put:  &config.KVPutResult{Revision: 1},
				}},
			},
		},
		{
			// etcd: a value compare on a key that does not exist never holds,
			// even against the empty value.
			name: "value compare on an absent key selects the failure branch",
			input: config.KVTxnInput{
				Compare: []config.KVCompare{{
					Range:     prodKey("/lock.json"),
					Target:    config.KVCompareValue,
					Result:    config.KVCompareEqual,
					WantValue: []byte(""),
				}},
				Success: []config.KVOp{putOp("prod", "/win.json", "yes")},
				Failure: []config.KVOp{putOp("prod", "/lose.json", "no")},
			},
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 2)
				m.kv.EXPECT().
					RangeQuery(
						gomock.Any(), prodKey("/lock.json"),
						int64(0), int64(0), false,
					).
					Return(nil, false, nil)
				expectPut(m, "prod", "/lose.json", "no", 4)
			},
			want: config.KVTxnResult{
				Succeeded: false,
				Revision:  4,
				Responses: []config.KVOpResult{{
					Kind: config.KVOpPut,
					Put:  &config.KVPutResult{Revision: 4},
				}},
			},
		},
		{
			name: "lease compare holds for every key of a range attached to the lease",
			input: config.KVTxnInput{
				Compare: []config.KVCompare{{
					Range:     prodKey("/lock.json"),
					Target:    config.KVCompareLease,
					Result:    config.KVCompareEqual,
					WantLease: 7,
				}},
				Success: []config.KVOp{putOp("prod", "/win.json", "yes")},
				Failure: []config.KVOp{putOp("prod", "/lose.json", "no")},
			},
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 2)
				m.kv.EXPECT().
					RangeQuery(
						gomock.Any(), prodKey("/lock.json"),
						int64(0), int64(0), false,
					).
					Return([]*domain.KVPair{{Lease: 7}, {Lease: 7}}, false, nil)
				expectPut(m, "prod", "/win.json", "yes", 5)
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  5,
				Responses: []config.KVOpResult{{
					Kind: config.KVOpPut,
					Put:  &config.KVPutResult{Revision: 5},
				}},
			},
		},
		{
			name: "a range op does not advance the revision so the current one is fetched",
			input: config.KVTxnInput{
				Success: []config.KVOp{{
					Kind: config.KVOpRange,
					Range: &config.KVRangeOp{
						Range: prodKey("/a.json"),
						Opts:  config.KVRangeOpts{Limit: 2},
					},
				}},
			},
			mockFunc: func(m mocks) {
				// The Txn's read transaction, then the range's own, which the
				// mock cannot flatten into it.
				expectReadTx(m, nil)
				expectReadTx(m, nil)
				m.kv.EXPECT().RevisionBounds(gomock.Any()).Return(domain.RevisionBounds{Current: 8}, nil)
				m.kv.EXPECT().
					RangeQuery(
						gomock.Any(), prodKey("/a.json"),
						int64(2), int64(0), false,
					).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json"}}, true, nil)
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  8,
				Responses: []config.KVOpResult{{
					Kind: config.KVOpRange,
					Range: &config.KVRangeResult{
						KVs:      []*domain.KVPair{{Namespace: "prod", Path: "/a.json"}},
						Revision: 8,
						More:     true,
						Count:    1,
					},
				}},
			},
		},
		{
			name:  "an empty transaction reports the current revision",
			input: config.KVTxnInput{},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(5), nil)
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  5,
				Responses: []config.KVOpResult{},
			},
		},
		{
			name: "an unknown op kind is a validation error",
			input: config.KVTxnInput{
				Success: []config.KVOp{{Kind: config.KVOpKind(99)}},
			},
			mockFunc: func(m mocks) { expectReadTx(m, nil) },
			wantErr:  "run op: validation: op: unknown transaction operation",
		},
		{
			name: "a nested transaction with no body is a validation error",
			input: config.KVTxnInput{
				Success: []config.KVOp{{Kind: config.KVOpTxn}},
			},
			mockFunc: func(m mocks) { expectReadTx(m, nil) },
			wantErr:  "run op: validation: txn: nested transaction is empty",
		},
		{
			name: "a failing compare read aborts the transaction",
			input: config.KVTxnInput{
				Compare: []config.KVCompare{{
					Range:  prodKey("/lock.json"),
					Target: config.KVCompareValue,
					Result: config.KVCompareEqual,
				}},
				Success: []config.KVOp{putOp("prod", "/win.json", "yes")},
			},
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					RangeQuery(
						gomock.Any(), prodKey("/lock.json"),
						int64(0), int64(0), false,
					).
					Return(nil, false, errors.New("db error"))
			},
			wantErr: "txn tx: compare range: range query: db error",
		},
		{
			name: "a failing op aborts the transaction",
			input: config.KVTxnInput{
				Success: []config.KVOp{putOp("prod", "/win.json", "yes")},
			},
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 2)
				m.schemaValidator.EXPECT().
					Validate(gomock.Any(), "prod", "/win.json", "yes", domain.FormatJSON).
					Return(nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), "prod", "/win.json", []byte("yes"), gomock.Any()).
					Return(nil, int64(0), errors.New("db error"))
			},
			wantErr: "txn tx: txn put: put key tx: put key: db error",
		},
		{
			name: "a nested transaction's result is carried in the response",
			input: config.KVTxnInput{
				Success: []config.KVOp{{
					Kind: config.KVOpTxn,
					Txn: &config.KVTxnInput{
						Success: []config.KVOp{putOp("prod", "/nested.json", "v")},
					},
				}},
			},
			mockFunc: func(m mocks) {
				// The outer Txn and the nested Put each open a boundary the
				// mock cannot flatten; the nested Txn joins the outer one.
				expectPassthroughTx(m, 2)
				expectPut(m, "prod", "/nested.json", "v", 4)
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  4,
				Responses: []config.KVOpResult{{
					Kind: config.KVOpTxn,
					Txn: &config.KVTxnResult{
						Succeeded: true,
						Revision:  4,
						Responses: []config.KVOpResult{{
							Kind: config.KVOpPut,
							Put:  &config.KVPutResult{Revision: 4},
						}},
					},
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			expectNamespacesRegistered(m)

			capture := &notifyCapture{}
			captureNotifications(m, capture)
			tt.mockFunc(m)

			got, err := svc.Txn(t.Context(), tt.input)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// rangeAtRev is a single-key range op at revision rev.
func rangeAtRev(path string, rev int64) config.KVOp {
	return config.KVOp{
		Kind: config.KVOpRange,
		Range: &config.KVRangeOp{
			Range: prodKey(path),
			Opts:  config.KVRangeOpts{Revision: rev},
		},
	}
}

// expectRevisionStore models the store's revision bounds the way bbolt does:
// starting at before, and advanced by every Put to the revision it allocates.
// A range checked after a Put therefore sees the Put's revision as current —
// which is exactly what a range at a revision must not be checked against.
func expectRevisionStore(m mocks, before domain.RevisionBounds, boundsReads int, puts ...string) {
	bounds := before

	m.kv.EXPECT().RevisionBounds(gomock.Any()).Times(boundsReads).DoAndReturn(
		func(context.Context) (domain.RevisionBounds, error) { return bounds, nil },
	)

	for _, path := range puts {
		m.schemaValidator.EXPECT().
			Validate(gomock.Any(), "prod", path, "v", domain.FormatJSON).
			Return(nil)
		m.kv.EXPECT().
			PutKey(gomock.Any(), "prod", path, []byte("v"), gomock.Any()).
			DoAndReturn(func(context.Context, string, string, []byte, domain.LeaseAssignment) (*domain.KVPair, int64, error) {
				bounds.Current++

				return nil, bounds.Current, nil
			})
	}
}

// TestService_Txn_RangeAtRevisionChecksTheReadView covers etcd's rule that a
// range inside a writing Txn is checked against the revision before the Txn,
// not against the one the Txn's own writes have already allocated.
func TestService_Txn_RangeAtRevisionChecksTheReadView(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		input       config.KVTxnInput
		mockFunc    func(m mocks, log *callLog)
		errIs       error
		wantErr     string
		want        config.KVTxnResult
		wantLog     []string
		wantBatches int
	}{
		{
			name: "a range at the revision the txn's own put allocates is in the future",
			input: config.KVTxnInput{
				Success: []config.KVOp{putOp("prod", "/a.json", "v"), rangeAtRev("/a.json", 6)},
			},
			mockFunc: func(m mocks, log *callLog) {
				expectLoggedTx(m, log, 2)
				expectRevisionStore(m, domain.RevisionBounds{Current: 5}, 1, "/a.json")
			},
			errIs:   domain.ErrFutureRevision,
			wantErr: "txn tx: txn range: revision 6, current 5: revision is in the future",
			// The Put's own boundary commits inside the outer one, which rolls
			// back: nothing the Txn wrote survives.
			wantLog: []string{"tx begin", "tx begin", "tx commit", "tx rollback"},
		},
		{
			name: "a range below the compacted revision fails the whole write transaction",
			input: config.KVTxnInput{
				Success: []config.KVOp{putOp("prod", "/a.json", "v"), rangeAtRev("/a.json", 2)},
			},
			mockFunc: func(m mocks, log *callLog) {
				expectLoggedTx(m, log, 2)
				expectRevisionStore(m, domain.RevisionBounds{Current: 5, Compacted: 3}, 1, "/a.json")
			},
			errIs:   domain.ErrRevisionUnavailable,
			wantErr: "txn tx: txn range: revision 2, compacted 3: revision is no longer available",
			wantLog: []string{"tx begin", "tx begin", "tx commit", "tx rollback"},
		},
		{
			name: "a nested range at the revision the outer put allocates is in the future",
			input: config.KVTxnInput{
				Success: []config.KVOp{
					putOp("prod", "/a.json", "v"),
					{
						Kind: config.KVOpTxn,
						Txn:  &config.KVTxnInput{Success: []config.KVOp{rangeAtRev("/a.json", 6)}},
					},
				},
			},
			mockFunc: func(m mocks, log *callLog) {
				expectLoggedTx(m, log, 2)
				expectRevisionStore(m, domain.RevisionBounds{Current: 5}, 1, "/a.json")
			},
			errIs:   domain.ErrFutureRevision,
			wantErr: "txn tx: txn nested: txn range: revision 6, current 5: revision is in the future",
			wantLog: []string{"tx begin", "tx begin", "tx commit", "tx rollback"},
		},
		{
			name: "a range at the pre-txn revision after a put succeeds",
			input: config.KVTxnInput{
				Success: []config.KVOp{putOp("prod", "/a.json", "v"), rangeAtRev("/b.json", 5)},
			},
			mockFunc: func(m mocks, log *callLog) {
				expectLoggedTx(m, log, 2)
				// Read up front, then again by the range's own RangeQuery,
				// which by then sees the Put's revision.
				expectRevisionStore(m, domain.RevisionBounds{Current: 5}, 2, "/a.json")
				expectReadTx(m, log)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/b.json"), int64(0), int64(5), false).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/b.json", Value: []byte("old")}}, false, nil)
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  6,
				Responses: []config.KVOpResult{
					{Kind: config.KVOpPut, Put: &config.KVPutResult{Revision: 6}},
					{
						Kind: config.KVOpRange,
						Range: &config.KVRangeResult{
							KVs:      []*domain.KVPair{{Namespace: "prod", Path: "/b.json", Value: []byte("old")}},
							Revision: 6,
							Count:    1,
						},
					},
				},
			},
			wantLog: []string{
				"tx begin",
				"tx begin", "tx commit",
				"read tx begin", "read tx end",
				"tx commit",
			},
			wantBatches: 1,
		},
		{
			// No range reads at a revision, so the bounds are not needed: the
			// mock has no RevisionBounds expectation and fails on a call.
			name: "a writing txn with no range at a revision does not read the bounds",
			input: config.KVTxnInput{
				Success: []config.KVOp{putOp("prod", "/a.json", "v")},
			},
			mockFunc: func(m mocks, log *callLog) {
				expectLoggedTx(m, log, 2)
				expectRevisionStore(m, domain.RevisionBounds{Current: 5}, 0, "/a.json")
			},
			want: config.KVTxnResult{
				Succeeded: true,
				Revision:  6,
				Responses: []config.KVOpResult{
					{Kind: config.KVOpPut, Put: &config.KVPutResult{Revision: 6}},
				},
			},
			wantLog:     []string{"tx begin", "tx begin", "tx commit", "tx commit"},
			wantBatches: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			expectNamespacesRegistered(m)

			capture := &notifyCapture{}
			captureNotifications(m, capture)

			log := &callLog{}
			tt.mockFunc(m, log)

			got, err := svc.Txn(t.Context(), tt.input)

			assert.Equal(t, tt.wantLog, log.snapshot())

			capture.mu.Lock()
			batches := len(capture.batches)
			capture.mu.Unlock()
			// A failed Txn publishes nothing: the Put's event was buffered and
			// dropped with the rollback.
			assert.Equal(t, tt.wantBatches, batches)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_Txn_PublishesAfterTheCommit(t *testing.T) {
	t.Parallel()

	svc, m, _ := setupService(t)
	expectNamespacesRegistered(m)

	log := &callLog{}

	expectLoggedTx(m, log, 2)
	m.schemaValidator.EXPECT().
		Validate(gomock.Any(), "prod", "/lock.json", "mine", domain.FormatJSON).
		Return(nil)
	m.kv.EXPECT().
		RangeQuery(gomock.Any(), prodKey("/lock.json"), int64(0), int64(0), false).
		Return(nil, false, nil)
	m.kv.EXPECT().
		PutKey(gomock.Any(), "prod", "/lock.json", []byte("mine"), gomock.Any()).
		Return(nil, int64(1), nil)
	m.watcher.EXPECT().
		NotifyBatch(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, events []domain.WatchEvent) {
			for _, ev := range events {
				log.add("notify " + ev.Type.String())
			}
		})

	_, err := svc.Txn(t.Context(), config.KVTxnInput{
		Compare: []config.KVCompare{{
			Range:        prodKey("/lock.json"),
			Target:       config.KVCompareCreateRevision,
			Result:       config.KVCompareEqual,
			WantRevision: 0,
		}},
		Success: []config.KVOp{putOp("prod", "/lock.json", "mine")},
	})
	require.NoError(t, err)

	// A notification before the outermost "tx commit" would let a watcher
	// observe a write a later failing operation rolls back.
	assert.Equal(t, []string{
		"tx begin",
		"tx begin",
		"tx commit",
		"tx commit",
		"notify CREATED",
	}, log.snapshot())
}

func TestService_Txn_PublishesNothingOnRollback(t *testing.T) {
	t.Parallel()

	svc, m, _ := setupService(t)
	expectNamespacesRegistered(m)

	// No watcher expectation at all: gomock fails the test on any call, which
	// is a stronger statement than counting zero afterwards. The first Put
	// succeeds and buffers its event, so the buffer is non-empty when the
	// second one fails — the event still must not reach the watcher.
	expectPassthroughTx(m, 3)
	expectPut(m, "prod", "/a.json", "v", 1)
	m.schemaValidator.EXPECT().
		Validate(gomock.Any(), "prod", "/b.json", "v", domain.FormatJSON).
		Return(nil)
	m.kv.EXPECT().
		PutKey(gomock.Any(), "prod", "/b.json", []byte("v"), gomock.Any()).
		Return(nil, int64(0), errors.New("db error"))

	_, err := svc.Txn(t.Context(), config.KVTxnInput{
		Success: []config.KVOp{
			putOp("prod", "/a.json", "v"),
			putOp("prod", "/b.json", "v"),
		},
	})
	require.ErrorContains(t, err, "txn tx: txn put: put key tx: put key: db error")
}

func TestService_Txn_PublishesEachWriteOnceAfterTheOuterCommit(t *testing.T) {
	t.Parallel()

	svc, m, _ := setupService(t)
	expectNamespacesRegistered(m)

	log := &callLog{}

	expectLoggedTx(m, log, 4)
	expectPut(m, "prod", "/a.json", "v", 1)
	m.schemaValidator.EXPECT().
		Validate(gomock.Any(), "prod", "/b.json", "v", domain.FormatJSON).
		Return(nil)
	m.kv.EXPECT().
		PutKey(gomock.Any(), "prod", "/b.json", []byte("v"), gomock.Any()).
		Return(&domain.KVPair{Namespace: "prod", Path: "/b.json", Value: []byte("old")}, int64(2), nil)
	m.kv.EXPECT().
		DeleteRangeKeys(gomock.Any(), prodKey("/c.json"), true).
		Return([]*domain.KVPair{{Namespace: "prod", Path: "/c.json"}}, int64(2), nil)
	m.watcher.EXPECT().
		NotifyBatch(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, events []domain.WatchEvent) {
			parts := make([]string, 0, len(events))
			for _, ev := range events {
				parts = append(parts, ev.Type.String()+" "+ev.Path)
			}

			log.add("notify batch: " + strings.Join(parts, " "))
		})

	res, err := svc.Txn(t.Context(), config.KVTxnInput{
		Success: []config.KVOp{
			putOp("prod", "/a.json", "v"),
			putOp("prod", "/b.json", "v"),
			{
				Kind:        config.KVOpDeleteRange,
				DeleteRange: &config.KVDeleteRangeOp{Range: prodKey("/c.json")},
			},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.Revision, "the response header carries the highest revision")

	// Three writes, one notification: every event of the transaction reaches
	// the watcher in one batch, in op order, after the outermost commit rather
	// than one after each inner boundary.
	assert.Equal(t, []string{
		"tx begin",
		"tx begin",
		"tx commit",
		"tx begin",
		"tx commit",
		"tx begin",
		"tx commit",
		"tx commit",
		"notify batch: CREATED /a.json UPDATED /b.json DELETED /c.json",
	}, log.snapshot())
}

func TestService_Txn_ReadOnlyRunsInOneReadTransaction(t *testing.T) {
	t.Parallel()

	svc, m, _ := setupService(t)

	log := &callLog{}

	// Every read must land inside one read transaction — that is what makes
	// the result one snapshot. No WithTx expectation: bbolt permits a single
	// writer, and taking it for a transaction that only reads would queue
	// every read behind every write. gomock fails on the unexpected call.
	// The range opens its own read transaction; the mock cannot flatten it
	// into the Txn's, so it shows up nested in the log.
	expectReadTx(m, log)
	expectReadTx(m, log)
	m.kv.EXPECT().RevisionBounds(gomock.Any()).DoAndReturn(func(context.Context) (domain.RevisionBounds, error) {
		log.add("revision bounds")

		return domain.RevisionBounds{Current: 3}, nil
	})
	m.kv.EXPECT().
		RangeQuery(gomock.Any(), prodKey("/a.json"), int64(0), int64(0), false).
		DoAndReturn(
			func(context.Context, domain.KeyRange, int64, int64, bool) ([]*domain.KVPair, bool, error) {
				log.add("range /a.json")

				return []*domain.KVPair{{Namespace: "prod", Path: "/a.json"}}, false, nil
			},
		)

	res, err := svc.Txn(t.Context(), config.KVTxnInput{
		Success: []config.KVOp{{
			Kind:  config.KVOpRange,
			Range: &config.KVRangeOp{Range: prodKey("/a.json")},
		}},
		Failure: []config.KVOp{{
			Kind:  config.KVOpRange,
			Range: &config.KVRangeOp{Range: prodKey("/b.json")},
		}},
	})
	require.NoError(t, err)
	assert.True(t, res.Succeeded)
	assert.Equal(t, int64(3), res.Revision)
	assert.Equal(t, []string{
		"read tx begin",
		"read tx begin",
		"revision bounds",
		"range /a.json",
		"read tx end",
		"read tx end",
	}, log.snapshot())
}

func TestService_Txn_WriteInTheUntakenBranchStillOpensTransaction(t *testing.T) {
	t.Parallel()

	svc, m, _ := setupService(t)

	log := &callLog{}

	// The branch is not known until the compares have been evaluated, and
	// evaluating them is part of the transaction — so a write that only the
	// failure branch would perform still takes the writable path.
	expectLoggedTx(m, log, 1)
	expectReadTx(m, log)
	m.kv.EXPECT().RevisionBounds(gomock.Any()).Return(domain.RevisionBounds{Current: 3}, nil)
	m.kv.EXPECT().
		RangeQuery(gomock.Any(), prodKey("/a.json"), int64(0), int64(0), false).
		Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json"}}, false, nil)

	res, err := svc.Txn(t.Context(), config.KVTxnInput{
		Success: []config.KVOp{{
			Kind:  config.KVOpRange,
			Range: &config.KVRangeOp{Range: prodKey("/a.json")},
		}},
		Failure: []config.KVOp{putOp("prod", "/b.json", "v")},
	})
	require.NoError(t, err)
	assert.True(t, res.Succeeded)
	assert.Equal(t, []string{"tx begin", "read tx begin", "read tx end", "tx commit"}, log.snapshot())
}
