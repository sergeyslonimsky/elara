package etcdv3_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	etcdv3_mock "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
)

// These tests pin the seam between the etcd servers and their Authorizer:
// which question each RPC asks, about which keys, for which principal, and how
// the answer reaches the wire. They hold for any Authorizer, so a new principal
// kind can be added behind the seam without touching the servers.

// authzCall is one question a server asked its Authorizer.
type authzCall struct {
	method    string // "range" or "operation"
	principal *domain.Principal
	keys      domain.KeyRange
	action    domain.Action
	op        domain.EtcdOperation
}

// recordingAuthz records every question and answers each with err.
type recordingAuthz struct {
	mu    sync.Mutex
	calls []authzCall
	err   error
}

func (r *recordingAuthz) AuthorizeRange(
	_ context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	return r.record(authzCall{method: "range", principal: principal, keys: keys, action: action})
}

func (r *recordingAuthz) AuthorizeOperation(
	_ context.Context,
	principal *domain.Principal,
	op domain.EtcdOperation,
) error {
	return r.record(authzCall{method: "operation", principal: principal, op: op})
}

func (r *recordingAuthz) record(c authzCall) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = append(r.calls, c)

	return r.err
}

func (r *recordingAuthz) snapshot() []authzCall {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]authzCall(nil), r.calls...)
}

var seamPrincipal = scoped([]string{"ns"}, domain.RoleWriter)

func seamCtx(t *testing.T) context.Context {
	t.Helper()

	return authctx.WithPrincipal(t.Context(), seamPrincipal)
}

func rangeCall(keys domain.KeyRange, action domain.Action) authzCall {
	return authzCall{method: "range", principal: seamPrincipal, keys: keys, action: action}
}

// keyCall is the question asked about the single key /{ns}{path}.
func keyCall(ns, path string, action domain.Action) authzCall {
	return rangeCall(key(ns, path), action)
}

func operationCall(op domain.EtcdOperation) authzCall {
	return authzCall{method: "operation", principal: seamPrincipal, op: op}
}

func key(ns, path string) domain.KeyRange {
	return domaintest.SingleKeyRange(domain.KeyRef{Namespace: ns, Path: path})
}

func putOp(k string) *etcdserverpb.RequestOp {
	return &etcdserverpb.RequestOp{Request: &etcdserverpb.RequestOp_RequestPut{
		RequestPut: &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")},
	}}
}

func TestAuthorizerSeam_KV(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		call func(context.Context, *etcdv3.KVServer) error
		want []authzCall
	}{
		{
			name: "Range asks about its key range for read",
			call: func(ctx context.Context, s *etcdv3.KVServer) error {
				_, err := s.Range(ctx, &etcdserverpb.RangeRequest{Key: []byte("/ns/a")})

				return err
			},
			want: []authzCall{rangeCall(key("ns", "/a"), domain.ActionRead)},
		},
		{
			name: "DeleteRange asks about its key range for write",
			call: func(ctx context.Context, s *etcdv3.KVServer) error {
				_, err := s.DeleteRange(ctx, &etcdserverpb.DeleteRangeRequest{
					Key: []byte("/ns/"), RangeEnd: []byte("/ns0"),
				})

				return err
			},
			want: []authzCall{rangeCall(domaintest.NamespaceKeyRange("ns"), domain.ActionWrite)},
		},
		{
			name: "Put asks about its namespace for write",
			call: func(ctx context.Context, s *etcdv3.KVServer) error {
				_, err := s.Put(ctx, &etcdserverpb.PutRequest{Key: []byte("/ns/k"), Value: []byte("v")})

				return err
			},
			want: []authzCall{keyCall("ns", "/k", domain.ActionWrite)},
		},
		{
			name: "Compact asks about the operation",
			call: func(ctx context.Context, s *etcdv3.KVServer) error {
				_, err := s.Compact(ctx, &etcdserverpb.CompactionRequest{})

				return err
			},
			want: []authzCall{operationCall(domain.EtcdOpCompact)},
		},
		{
			name: "Txn asks about every compare and every op of both branches, nested ones included",
			call: func(ctx context.Context, s *etcdv3.KVServer) error {
				// The fake usecase replays an empty result, which the response
				// conversion rejects; only the authorization before it matters.
				_, _ = s.Txn(ctx, &etcdserverpb.TxnRequest{
					Compare: []*etcdserverpb.Compare{{
						Key: []byte("/ns/c"), Target: etcdserverpb.Compare_VERSION,
						TargetUnion: &etcdserverpb.Compare_Version{Version: 1},
					}},
					Success: []*etcdserverpb.RequestOp{
						{Request: &etcdserverpb.RequestOp_RequestRange{
							RequestRange: &etcdserverpb.RangeRequest{Key: []byte("/ns/r")},
						}},
						putOp("/ns/p"),
						{Request: &etcdserverpb.RequestOp_RequestDeleteRange{
							RequestDeleteRange: &etcdserverpb.DeleteRangeRequest{Key: []byte("/ns/d")},
						}},
						{Request: &etcdserverpb.RequestOp_RequestTxn{
							RequestTxn: &etcdserverpb.TxnRequest{Success: []*etcdserverpb.RequestOp{putOp("/other/q")}},
						}},
					},
					Failure: []*etcdserverpb.RequestOp{putOp("/f/x")},
				})

				return nil
			},
			want: []authzCall{
				rangeCall(key("ns", "/c"), domain.ActionRead),
				rangeCall(key("ns", "/r"), domain.ActionRead),
				keyCall("ns", "/p", domain.ActionWrite),
				rangeCall(key("ns", "/d"), domain.ActionWrite),
				keyCall("other", "/q", domain.ActionWrite),
				keyCall("f", "/x", domain.ActionWrite),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			authz := &recordingAuthz{}
			s := etcdv3.NewKVServer(newFakeKVUsecase(), authz)

			require.NoError(t, tt.call(seamCtx(t), s))
			assert.Equal(t, tt.want, authz.snapshot())
		})
	}
}

func TestAuthorizerSeam_Lease(t *testing.T) {
	t.Parallel()

	held := []domain.KeyRef{{Namespace: "a", Path: "/k"}, {Namespace: "b", Path: "/k"}}

	tests := []struct {
		name string
		call func(context.Context, *etcdv3.LeaseServer) error
		want []authzCall
	}{
		{
			name: "LeaseGrant asks about the operation",
			call: func(ctx context.Context, s *etcdv3.LeaseServer) error {
				_, err := s.LeaseGrant(ctx, &etcdserverpb.LeaseGrantRequest{ID: 7, TTL: 30})

				return err
			},
			want: []authzCall{operationCall(domain.EtcdOpLeaseGrant)},
		},
		{
			// The operation once when the stream opens, then on every message
			// the operation again (a PAT's rights can shrink mid-stream) and
			// every held key's namespace for write, since renewing keeps them.
			name: "LeaseKeepAlive asks about the operation per stream and per message, then the keys for write",
			call: func(ctx context.Context, s *etcdv3.LeaseServer) error {
				err := s.LeaseKeepAlive(&fakeKeepAliveStream{ //nolint:contextcheck // the stream carries ctx
					ctx:  ctx,
					reqs: []*etcdserverpb.LeaseKeepAliveRequest{{ID: 7}, {ID: 7}},
				})
				if err != nil && err.Error() != "EOF" {
					return err
				}

				return nil
			},
			want: []authzCall{
				operationCall(domain.EtcdOpLeaseKeepAlive),
				operationCall(domain.EtcdOpLeaseKeepAlive),
				keyCall("a", "/k", domain.ActionWrite),
				keyCall("b", "/k", domain.ActionWrite),
				operationCall(domain.EtcdOpLeaseKeepAlive),
				keyCall("a", "/k", domain.ActionWrite),
				keyCall("b", "/k", domain.ActionWrite),
			},
		},
		{
			name: "LeaseRevoke asks about the operation, then every held key's namespace for write",
			call: func(ctx context.Context, s *etcdv3.LeaseServer) error {
				_, err := s.LeaseRevoke(ctx, &etcdserverpb.LeaseRevokeRequest{ID: 7})

				return err
			},
			want: []authzCall{
				operationCall(domain.EtcdOpLeaseRevoke),
				keyCall("a", "/k", domain.ActionWrite),
				keyCall("b", "/k", domain.ActionWrite),
			},
		},
		{
			name: "LeaseTimeToLive with keys asks about the operation, then every key's namespace for read",
			call: func(ctx context.Context, s *etcdv3.LeaseServer) error {
				_, err := s.LeaseTimeToLive(ctx, &etcdserverpb.LeaseTimeToLiveRequest{ID: 7, Keys: true})

				return err
			},
			want: []authzCall{
				operationCall(domain.EtcdOpLeaseTimeToLive),
				keyCall("a", "/k", domain.ActionRead),
				keyCall("b", "/k", domain.ActionRead),
			},
		},
		{
			// As etcd: the keys are checked even when not returned, because the
			// remaining TTL says when they will disappear.
			name: "LeaseTimeToLive without keys still asks about every key's namespace for read",
			call: func(ctx context.Context, s *etcdv3.LeaseServer) error {
				_, err := s.LeaseTimeToLive(ctx, &etcdserverpb.LeaseTimeToLiveRequest{ID: 7})

				return err
			},
			want: []authzCall{
				operationCall(domain.EtcdOpLeaseTimeToLive),
				keyCall("a", "/k", domain.ActionRead),
				keyCall("b", "/k", domain.ActionRead),
			},
		},
		{
			name: "LeaseLeases asks about the operation",
			call: func(ctx context.Context, s *etcdv3.LeaseServer) error {
				_, err := s.LeaseLeases(ctx, &etcdserverpb.LeaseLeasesRequest{})

				return err
			},
			want: []authzCall{operationCall(domain.EtcdOpLeaseList)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			authz := &recordingAuthz{}
			uc := &fakeLeaseUsecase{lease: liveLease(7, time.Minute, time.Minute), keys: held}
			s := etcdv3.NewLeaseServer(uc, fakeRevisionRepo{rev: 1}, authz)

			require.NoError(t, tt.call(seamCtx(t), s))
			assert.Equal(t, tt.want, authz.snapshot())
		})
	}
}

func TestAuthorizerSeam_MaintenanceAndCluster(t *testing.T) {
	t.Parallel()

	authz := &recordingAuthz{}
	repo := fakeRevisionRepo{rev: 1}
	snaps := etcdv3_mock.NewMocksnapshotter(gomock.NewController(t))
	m := etcdv3.NewMaintenanceServer(repo, nil, fakeDBStats{}, snaps, authz)
	c := etcdv3.NewClusterServer(repo, authz, nil)
	ctx := seamCtx(t)

	snaps.EXPECT().Snapshot(ctx, gomock.Any()).Return(nil)

	_, err := m.Status(ctx, &etcdserverpb.StatusRequest{})
	require.NoError(t, err)
	_, err = m.Alarm(ctx, &etcdserverpb.AlarmRequest{})
	require.NoError(t, err)
	require.NoError(t, m.Snapshot(&etcdserverpb.SnapshotRequest{}, &seamSnapshotStream{ctx: ctx}))
	_, err = c.MemberList(ctx, &etcdserverpb.MemberListRequest{})
	require.NoError(t, err)

	assert.Equal(t, []authzCall{
		operationCall(domain.EtcdOpMaintenanceStatus),
		operationCall(domain.EtcdOpMaintenanceAlarm),
		operationCall(domain.EtcdOpSnapshot),
		operationCall(domain.EtcdOpMemberList),
	}, authz.snapshot())
}

func TestAuthorizerSeam_Watch(t *testing.T) {
	t.Parallel()

	authz := &recordingAuthz{}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, authz)

	ctx, cancel := context.WithCancel(seamCtx(t))
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/ns/"), RangeEnd: []byte("/ns0")},
		},
	})

	waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)

	pub.push(domain.WatchEvent{
		Type: domain.EventTypeCreated, Path: "/k", Namespace: "ns", Revision: 4,
		Config: &domain.Config{Path: "/k", Namespace: "ns", Content: "v", Revision: 4, CreateRevision: 4, Version: 1},
	})
	waitForResps(t, stream, 2)

	cancel()
	awaitWatchExit(t, done)

	assert.Equal(t, []authzCall{
		rangeCall(domaintest.NamespaceKeyRange("ns"), domain.ActionRead),
		keyCall("ns", "/k", domain.ActionRead),
	}, authz.snapshot(), "creation asks about the range, each event about its namespace")
}

func TestAuthorizerSeam_ErrorMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		wantIs   error
		wantCode codes.Code
	}{
		{
			name:   "a refusal is etcd's permission denied",
			err:    fmt.Errorf("%w: not in scope", domain.ErrForbidden),
			wantIs: rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "an unauthenticated caller is etcd's user-empty error",
			err:    fmt.Errorf("authorize: %w", domain.ErrUnauthorized),
			wantIs: rpctypes.ErrGRPCUserEmpty,
		},
		{
			name:     "any other error is a failure to decide",
			err:      errors.New("policy store unavailable"),
			wantCode: codes.Internal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			s := etcdv3.NewKVServer(uc, &recordingAuthz{err: tt.err})

			_, err := s.Range(seamCtx(t), &etcdserverpb.RangeRequest{Key: []byte("/ns/a")})
			require.Error(t, err)

			if tt.wantIs != nil {
				require.ErrorIs(t, err, tt.wantIs)

				return
			}

			assert.Equal(t, tt.wantCode, status.Code(err))
		})
	}
}

// seamSnapshotStream is a Snapshot stream that accepts every message.
type seamSnapshotStream struct {
	grpc.ServerStream

	ctx context.Context //nolint:containedctx // a stream carries its context
}

func (s *seamSnapshotStream) Context() context.Context { return s.ctx }

func (*seamSnapshotStream) Send(*etcdserverpb.SnapshotResponse) error { return nil }
