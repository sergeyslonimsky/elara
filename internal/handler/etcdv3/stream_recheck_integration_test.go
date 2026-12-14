//go:build integration

package etcdv3_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/token"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

const (
	// recheckInterval is how often the test port re-authenticates open streams.
	recheckInterval = 200 * time.Millisecond
	// streamEndBound is how long an open stream may outlive its credential:
	// a few re-check intervals plus slack for a loaded CI runner.
	streamEndBound = 5*recheckInterval + 2*time.Second
	// recheckLeaseTTL is the TTL, in seconds, of the lease a stream keeps alive.
	recheckLeaseTTL = 2
	// recheckWatchPrefix is the prefix the credential watches, in "prod".
	recheckWatchPrefix = "/prod/"
	// recheckLeasedKey is the key the credential attaches to its lease.
	recheckLeasedKey = "/prod/recheck-leased.json"
	// recheckEventKey is the key an admin writes to produce watch events.
	recheckEventKey = "/prod/api.json"
)

// streamResult is one Recv of a stream read in the background.
type streamResult[T any] struct {
	resp T
	err  error
}

// recvFeed reads a stream in the background until its Recv fails, which is
// the last result the feed carries before it closes.
func recvFeed[T any](recv func() (T, error)) <-chan streamResult[T] {
	feed := make(chan streamResult[T], 64)

	go func() {
		defer close(feed)

		for {
			resp, err := recv()
			feed <- streamResult[T]{resp: resp, err: err}

			if err != nil {
				return
			}
		}
	}()

	return feed
}

// next returns the feed's next result, failing the test if none arrives
// within timeout.
func next[T any](t *testing.T, feed <-chan streamResult[T], timeout time.Duration) streamResult[T] {
	t.Helper()

	select {
	case res, ok := <-feed:
		require.True(t, ok, "feed closed without a result")

		return res
	case <-time.After(timeout):
		require.FailNow(t, "no stream result in time", "waited %s", timeout)

		return streamResult[T]{}
	}
}

// credentialStreams are a Watch on recheckWatchPrefix and a LeaseKeepAlive on
// a lease holding recheckLeasedKey, both opened over a bare gRPC connection
// that sends the credential as the etcd `token` metadata. Unlike clientv3 the
// connection never logs in again, so the error a stream ends with is exactly
// what the server answered.
type credentialStreams struct {
	leaseID   int64
	watch     <-chan streamResult[*etcdserverpb.WatchResponse]
	keepAlive etcdserverpb.Lease_LeaseKeepAliveClient
}

// openCredentialStreams grants a lease with secret, attaches recheckLeasedKey
// to it, and opens the watch and the keepalive, each proven live: the watch
// is created and the keepalive renewed once.
func openCredentialStreams(t *testing.T, addr, secret string) credentialStreams {
	t.Helper()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	ctx := metadata.AppendToOutgoingContext(t.Context(), rpctypes.TokenFieldNameGRPC, secret)

	lease, err := etcdserverpb.NewLeaseClient(conn).LeaseGrant(
		ctx,
		&etcdserverpb.LeaseGrantRequest{TTL: recheckLeaseTTL},
	)
	require.NoError(t, err)

	_, err = etcdserverpb.NewKVClient(conn).Put(ctx, &etcdserverpb.PutRequest{
		Key:   []byte(recheckLeasedKey),
		Value: []byte(`{"leased":true}`),
		Lease: lease.GetID(),
	})
	require.NoError(t, err)

	watch, err := etcdserverpb.NewWatchClient(conn).Watch(ctx)
	require.NoError(t, err)
	require.NoError(t, watch.Send(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{CreateRequest: &etcdserverpb.WatchCreateRequest{
			Key:      []byte(recheckWatchPrefix),
			RangeEnd: []byte(clientv3.GetPrefixRangeEnd(recheckWatchPrefix)),
		}},
	}))

	feed := recvFeed(watch.Recv)
	created := next(t, feed, streamEndBound)
	require.NoError(t, created.err)
	require.True(t, created.resp.GetCreated(), "watch created")
	require.False(t, created.resp.GetCanceled(), "watch not refused: %s", created.resp.GetCancelReason())

	keepAlive, err := etcdserverpb.NewLeaseClient(conn).LeaseKeepAlive(ctx)
	require.NoError(t, err)
	require.NoError(t, keepAlive.Send(&etcdserverpb.LeaseKeepAliveRequest{ID: lease.GetID()}))

	renewed, err := keepAlive.Recv()
	require.NoError(t, err)
	require.Positive(t, renewed.GetTTL(), "keepalive renews the lease")

	return credentialStreams{leaseID: lease.GetID(), watch: feed, keepAlive: keepAlive}
}

// requireEventDelivered has admin write recheckEventKey and requires the
// watch to deliver it.
func requireEventDelivered(t *testing.T, admin *clientv3.Client, streams credentialStreams) {
	t.Helper()

	_, err := admin.Put(t.Context(), recheckEventKey, `{"event":"before"}`)
	require.NoError(t, err)

	res := next(t, streams.watch, streamEndBound)
	require.NoError(t, res.err)
	require.Len(t, res.resp.GetEvents(), 1)
	assert.Equal(t, recheckEventKey, string(res.resp.GetEvents()[0].GetKv().GetKey()))
}

// keepAliveUntilEnded keeps renewing the lease on the open keepalive stream,
// as a client would, until the stream ends, and returns the error it ends
// with, failing the test if it is still open after streamEndBound. Each stream
// re-checks on its own ticker, so renewals may still be answered for up to an
// interval after another stream of the same credential has ended.
func keepAliveUntilEnded(t *testing.T, streams credentialStreams) error {
	t.Helper()

	feed := recvFeed(streams.keepAlive.Recv)
	deadline := time.After(streamEndBound)

	for {
		// A Send on a stream the server already ended may fail with io.EOF;
		// the stream's status is what its Recv returns either way.
		_ = streams.keepAlive.Send(&etcdserverpb.LeaseKeepAliveRequest{ID: streams.leaseID})

		select {
		case res := <-feed:
			if res.err != nil {
				return res.err
			}

			require.Positive(t, res.resp.GetTTL(), "an answered keepalive renews the lease")
		case <-deadline:
			require.FailNow(t, "keepalive stream still open", "after %s", streamEndBound)
		}

		select {
		case <-time.After(recheckInterval / 4):
		case <-deadline:
			require.FailNow(t, "keepalive stream still open", "after %s", streamEndBound)
		}
	}
}

// requireLeaseExpires requires the lease to run out, and its key to go with
// it, now that nothing renews it.
func requireLeaseExpires(t *testing.T, admin *clientv3.Client, leaseID int64) {
	t.Helper()

	require.Eventually(t, func() bool {
		got, err := admin.Get(t.Context(), recheckLeasedKey)

		return err == nil && len(got.Kvs) == 0
	}, recheckLeaseTTL*time.Second+streamEndBound, 50*time.Millisecond, "the unrenewed lease expires with its key")

	ttl, err := admin.TimeToLive(t.Context(), clientv3.LeaseID(leaseID))
	require.NoError(t, err)
	assert.Equal(t, int64(-1), ttl.TTL, "the lease is gone")
}

// startRecheckPort boots a suite with an auth-enabled etcd port re-checking
// streams every recheckInterval and the lease expirer running, and returns
// it with an admin client holding an unrestricted service token.
func startRecheckPort(t *testing.T) (*itest.Suite, string, *clientv3.Client) {
	t.Helper()

	s := itest.New(t)
	addr := s.StartEtcdWithStreamRecheck(t, recheckInterval)
	s.StartLeaseExpirer(t)

	_, adminRaw := seedToken(t, s, "ci-recheck-admin", "elara_recheck-admin", []string{"*"})
	admin, err := newAuthClient(t, clientv3.Config{Endpoints: []string{addr}, Token: adminRaw})
	require.NoError(t, err)

	return s, addr, admin
}

// seedRecheckToken stores a writer token on prod and returns its ID and raw
// secret.
func seedRecheckToken(t *testing.T, s *itest.Suite) (string, string) {
	t.Helper()

	const raw = "elara_recheck-writer"

	tok := &domain.Token{
		ID:         uuid.New().String(),
		IssuedBy:   itest.DefaultPersonas["admin"].Email,
		Name:       "recheck",
		Username:   "ci-recheck",
		TokenHash:  token.HashRawToken(raw),
		Namespaces: []string{"prod"},
		Role:       domain.RoleWriter,
		CreatedAt:  time.Now().UTC(),
	}
	require.NoError(t, tok.Validate())
	require.NoError(t, s.Adapters.AuthTokens.Create(t.Context(), tok))

	return tok.ID, raw
}

// TestIntegration_StreamRecheck_RevokedCredentialEndsOpenStreams opens a Watch
// and a LeaseKeepAlive with a credential, proves both live, then invalidates
// the credential: both streams must end with the invalid-token error within a
// few re-check intervals, the watch must deliver nothing more, and the lease,
// no longer renewed, must expire with its key.
func TestIntegration_StreamRecheck_RevokedCredentialEndsOpenStreams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// seed creates the credential and returns its secret and the action
		// that invalidates it.
		seed func(t *testing.T, s *itest.Suite) (string, func(t *testing.T))
	}{
		{
			name: "service token revoked by an admin",
			seed: func(t *testing.T, s *itest.Suite) (string, func(t *testing.T)) {
				t.Helper()

				id, raw := seedRecheckToken(t, s)

				return raw, func(t *testing.T) {
					t.Helper()

					admin := s.UserInfo(t, itest.DefaultPersonas["admin"].Email)
					require.NoError(t, s.Services.Token.Revoke(t.Context(), admin, id))
				}
			},
		},
		{
			name: "pat revoked by its owner",
			seed: func(t *testing.T, s *itest.Suite) (string, func(t *testing.T)) {
				t.Helper()

				seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "prod"))
				pat := s.IssuePAT(t, patOwnerEmail, domain.PATScope{})

				return pat.Secret, func(t *testing.T) {
					t.Helper()

					require.NoError(t, s.Services.PAT.RevokeMine(t.Context(), s.UserInfo(t, patOwnerEmail), pat.ID))
				}
			},
		},
		{
			name: "pat owner deactivated",
			seed: func(t *testing.T, s *itest.Suite) (string, func(t *testing.T)) {
				t.Helper()

				seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "prod"))
				pat := s.IssuePAT(t, patOwnerEmail, domain.PATScope{})

				return pat.Secret, func(t *testing.T) {
					t.Helper()

					owner := s.UserInfo(t, patOwnerEmail)
					_, err := s.Services.User.Deactivate(
						t.Context(),
						s.UserInfo(t, itest.DefaultPersonas["admin"].Email),
						uuid.MustParse(owner.UserID),
					)
					require.NoError(t, err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, addr, admin := startRecheckPort(t)
			secret, invalidate := tt.seed(t, s)

			streams := openCredentialStreams(t, addr, secret)
			requireEventDelivered(t, admin, streams)

			invalidate(t)
			invalidated := time.Now()

			ended := next(t, streams.watch, streamEndBound)
			require.ErrorIs(t, ended.err, rpctypes.ErrGRPCInvalidAuthToken, "the watch ends with that error")
			t.Logf("watch ended %s after the credential was invalidated", time.Since(invalidated))

			_, err := admin.Put(t.Context(), recheckEventKey, `{"event":"after"}`)
			require.NoError(t, err)

			_, open := <-streams.watch
			assert.False(t, open, "the ended watch delivers nothing more")

			require.ErrorIs(
				t,
				keepAliveUntilEnded(t, streams),
				rpctypes.ErrGRPCInvalidAuthToken,
				"the keepalive ends too",
			)
			t.Logf("keepalive ended %s after the credential was invalidated", time.Since(invalidated))

			requireLeaseExpires(t, admin, streams.leaseID)
		})
	}
}

// TestIntegration_StreamRecheck_PATOwnerLosesGroup removes a PAT owner from
// the group granting the watched namespace while a Watch and a LeaseKeepAlive
// are open with the PAT. The PAT itself stays valid, so the streams are not
// ended for it; instead the watch delivers no further events in the namespace
// and the next keepalive of a lease holding a key there is refused.
func TestIntegration_StreamRecheck_PATOwnerLosesGroup(t *testing.T) {
	t.Parallel()

	s, addr, admin := startRecheckPort(t)
	seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "prod"))
	pat := s.IssuePAT(t, patOwnerEmail, domain.PATScope{})

	streams := openCredentialStreams(t, addr, pat.Secret)
	requireEventDelivered(t, admin, streams)

	s.RemoveFromGroup(t, patOwnerEmail, patOwnerGroup)

	_, err := admin.Put(t.Context(), recheckEventKey, `{"event":"after"}`)
	require.NoError(t, err)

	// Several re-check intervals: long enough for an event, were one sent.
	quiet := time.After(5 * recheckInterval)

watch:
	for {
		select {
		case res, open := <-streams.watch:
			if !open {
				break watch
			}

			if res.err != nil {
				t.Logf("watch ended after the group was removed: %v", res.err)

				break watch
			}

			assert.Empty(t, res.resp.GetEvents(), "no event in the namespace reaches the watch")
		case <-quiet:
			break watch
		}
	}

	require.ErrorIs(t, keepAliveUntilEnded(t, streams), rpctypes.ErrGRPCPermissionDenied, "the renewal is refused")

	requireLeaseExpires(t, admin, streams.leaseID)
}
