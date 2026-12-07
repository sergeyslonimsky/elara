package etcdv3_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

// A request that reaches a server without a principal — an interceptor that
// was never installed — is refused by the production authorizer, not let
// through as if authentication were off.
func TestAuthorizerSeam_ProductionAuthorizerRefusesMissingPrincipal(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	s := etcdv3.NewKVServer(uc, etcdauthz.New(tokenscope.New(), nil))

	_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{Key: []byte("/ns/k"), Value: []byte("v")})
	require.ErrorIs(t, err, rpctypes.ErrGRPCUserEmpty)
	assert.Empty(t, uc.pairs)

	_, err = s.Range(t.Context(), &etcdserverpb.RangeRequest{Key: []byte("/ns/k")})
	require.ErrorIs(t, err, rpctypes.ErrGRPCUserEmpty)
}

// A failure to decide reaches the client as a fixed Internal message; the
// cause stays in the server log.
func TestAuthorizerSeam_InternalErrorDoesNotLeakTheCause(t *testing.T) {
	t.Parallel()

	s := etcdv3.NewKVServer(
		newFakeKVUsecase(),
		&recordingAuthz{err: errors.New("policy store at 10.0.0.7 unavailable")},
	)

	_, err := s.Range(seamCtx(t), &etcdserverpb.RangeRequest{Key: []byte("/ns/a")})
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.NotContains(t, status.Convert(err).Message(), "10.0.0.7")
}

// failAfterFirst allows the first question (the watch creation) and fails to
// answer every later one.
type failAfterFirst struct {
	calls atomic.Int32
}

func (f *failAfterFirst) AuthorizeRange(context.Context, *domain.Principal, domain.KeyRange, domain.Action) error {
	if f.calls.Add(1) == 1 {
		return nil
	}

	return errors.New("policy store unavailable")
}

func (f *failAfterFirst) AuthorizeOperation(context.Context, *domain.Principal, domain.EtcdOperation) error {
	return nil
}

// An event the server cannot authorize ends that watch with a reason instead
// of being dropped silently.
func TestWatchServer_PerEventAuthorizationFailureCancelsTheWatch(t *testing.T) {
	t.Parallel()

	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, &failAfterFirst{})

	ctx, cancel := context.WithCancel(seamCtx(t))
	defer cancel()

	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/ns/"), RangeEnd: []byte("/ns0")},
		},
	})

	resps := waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)
	require.True(t, resps[0].GetCreated())

	pub.push(domain.WatchEvent{
		Type: domain.EventTypeCreated, Path: "/k", Namespace: "ns", Revision: 4,
		Config: &domain.Config{Path: "/k", Namespace: "ns", Content: "v", Revision: 4, CreateRevision: 4, Version: 1},
	})

	resps = waitForResps(t, stream, 2)
	assert.True(t, resps[1].GetCanceled(), "the watch is cancelled")
	assert.Equal(t, resps[0].GetWatchId(), resps[1].GetWatchId())
	assert.NotEmpty(t, resps[1].GetCancelReason())
	assert.Empty(t, resps[1].GetEvents(), "the unauthorized event is not delivered")

	require.Never(t, func() bool { return len(stream.snapshotResps()) > 2 }, 50*time.Millisecond, 5*time.Millisecond,
		"nothing follows the cancellation")

	// clientv3 never sends a CancelRequest for a watch the server cancelled, so
	// the subscription must be released now, while the stream stays open.
	require.Eventually(t, func() bool { return pub.subscriptionCount() == 0 }, time.Second, 5*time.Millisecond,
		"the cancelled watch's publisher subscription is released")

	// A late client cancel of the same watch is not answered a second time.
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CancelRequest{
			CancelRequest: &etcdserverpb.WatchCancelRequest{WatchId: resps[0].GetWatchId()},
		},
	})

	require.Never(t, func() bool { return len(stream.snapshotResps()) > 2 }, 50*time.Millisecond, 5*time.Millisecond,
		"exactly one Canceled per watch")

	cancel()
	awaitWatchExit(t, done)
}
