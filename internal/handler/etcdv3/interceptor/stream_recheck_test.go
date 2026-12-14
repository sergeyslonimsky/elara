package interceptor_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3/interceptor"
)

const (
	// testRecheckInterval is short so a failing re-check ends a stream within
	// milliseconds.
	testRecheckInterval = 10 * time.Millisecond
	// streamDeadline bounds how long a test waits for the interceptor to return.
	streamDeadline = 5 * time.Second
)

// errHandlerDone is what every test handler returns: the interceptor must pass
// it through while the credential holds and replace it once a re-check fails.
var errHandlerDone = errors.New("handler done")

// recheckAuthenticator is a service token and PAT authenticator whose first
// okCalls calls admit the credential and every later one fails with err. The
// secret's prefix decides which of its two methods the interceptor calls.
type recheckAuthenticator struct {
	okCalls   int64
	err       error
	token     *domain.Token
	principal *domain.Principal
	// reachAt is the call count at which reached is closed.
	reachAt int64
	reached chan struct{}

	calls atomic.Int64
	once  sync.Once
}

func newRecheckAuthenticator(okCalls int64, err error, reachAt int64) *recheckAuthenticator {
	return &recheckAuthenticator{
		okCalls:   okCalls,
		err:       err,
		token:     validToken(),
		principal: domain.PATPrincipal(domain.PATGrant{PATID: "p1", OwnerID: "owner-1", OwnerEmail: "a@example.com"}),
		reachAt:   reachAt,
		reached:   make(chan struct{}),
	}
}

func (a *recheckAuthenticator) AuthenticateSecret(_ context.Context, _, _ string) (*domain.Token, error) {
	if a.admit() {
		return a.token, nil
	}

	return nil, a.err
}

func (a *recheckAuthenticator) Authenticate(_ context.Context, _, _ string) (*domain.Principal, error) {
	if a.admit() {
		return a.principal, nil
	}

	return nil, a.err
}

// admit counts a call and reports whether it is one that succeeds.
func (a *recheckAuthenticator) admit() bool {
	n := a.calls.Add(1)
	if n >= a.reachAt {
		a.once.Do(func() { close(a.reached) })
	}

	return n <= a.okCalls
}

// blockingServerStream is a grpc.ServerStream whose RecvMsg blocks until the
// test ends, as a client that never sends again would, and which counts the
// messages sent through it.
type blockingServerStream struct {
	grpc.ServerStream

	ctx    context.Context //nolint:containedctx // test helper; a ServerStream returns its context
	closed chan struct{}
	sent   atomic.Int64
}

func newBlockingServerStream(t *testing.T, ctx context.Context) *blockingServerStream {
	t.Helper()

	ss := &blockingServerStream{ctx: ctx, closed: make(chan struct{})}
	t.Cleanup(func() { close(ss.closed) })

	return ss
}

func (s *blockingServerStream) Context() context.Context { return s.ctx }

func (s *blockingServerStream) RecvMsg(any) error {
	<-s.closed

	return io.EOF
}

func (s *blockingServerStream) SendMsg(any) error {
	s.sent.Add(1)

	return nil
}

// runStream runs the interceptor's Stream around handler and returns its
// error, failing the test if it does not return within streamDeadline.
func runStream(
	t *testing.T,
	ti *interceptor.TokenInterceptor,
	ss grpc.ServerStream,
	handler grpc.StreamHandler,
) error {
	t.Helper()

	done := make(chan error, 1)

	go func() {
		done <- ti.Stream()(nil, ss, &grpc.StreamServerInfo{FullMethod: "/etcdserverpb.Watch/Watch"}, handler)
	}()

	select {
	case err := <-done:
		return err
	case <-time.After(streamDeadline):
		require.FailNow(t, "stream interceptor did not return")

		return nil
	}
}

func TestTokenInterceptor_Stream_RecheckFails(t *testing.T) {
	t.Parallel()

	invalid := fmt.Errorf("revoked: %w", domain.ErrInvalidCredential)

	tests := []struct {
		name   string
		secret string
		auth   *recheckAuthenticator
		// wantMinCalls is the least number of authentications: the admission
		// plus every re-check up to the failing one.
		wantMinCalls int64
		errIs        error
		// wantCode and wantErr are checked when errIs is nil.
		wantCode codes.Code
		wantErr  string
	}{
		{
			name:         "service token revoked after admission",
			secret:       testRawToken,
			auth:         newRecheckAuthenticator(1, invalid, 0),
			wantMinCalls: 2,
			errIs:        rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:         "service token passing several re-checks before it is revoked",
			secret:       testRawToken,
			auth:         newRecheckAuthenticator(3, invalid, 0),
			wantMinCalls: 4,
			errIs:        rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:         "pat revoked or its owner deactivated after admission",
			secret:       testPATSecret,
			auth:         newRecheckAuthenticator(1, invalid, 0),
			wantMinCalls: 2,
			errIs:        rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:         "pat re-check failing for a reason other than the credential",
			secret:       testPATSecret,
			auth:         newRecheckAuthenticator(1, errors.New("store unavailable"), 0),
			wantMinCalls: 2,
			wantCode:     codes.Internal,
			wantErr:      "authentication failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ti := interceptor.NewTokenInterceptor(
				tt.auth,
				interceptor.WithPATs(tt.auth),
				interceptor.WithStreamRecheckInterval(testRecheckInterval),
			)
			ss := newBlockingServerStream(t, contextWithEtcdToken(t.Context(), tt.secret))

			var recvErr, sendErr, ctxErr error

			handler := func(_ any, stream grpc.ServerStream) error {
				recvErr = stream.RecvMsg(&etcdserverpb.WatchRequest{})
				sendErr = stream.SendMsg(&etcdserverpb.WatchResponse{})
				ctxErr = stream.Context().Err()

				return errHandlerDone
			}

			err := runStream(t, ti, ss, handler)

			assert.GreaterOrEqual(t, tt.auth.calls.Load(), tt.wantMinCalls)
			assert.Zero(t, ss.sent.Load(), "nothing is sent after the re-check failed")
			require.ErrorIs(t, ctxErr, context.Canceled, "the stream context is cancelled")

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorIs(t, recvErr, tt.errIs, "a blocked RecvMsg returns the failure")
				require.ErrorIs(t, sendErr, tt.errIs, "SendMsg refuses with the failure")

				return
			}

			for _, got := range []error{err, recvErr, sendErr} {
				require.ErrorContains(t, got, tt.wantErr)
				assert.Equal(t, tt.wantCode, status.Code(got))
			}
		})
	}
}

func TestTokenInterceptor_Stream_RecheckPasses(t *testing.T) {
	t.Parallel()

	invalid := fmt.Errorf("unknown: %w", domain.ErrInvalidCredential)

	tests := []struct {
		name   string
		secret string // empty sends no credential
		skip   bool
		auth   *recheckAuthenticator
		// waitCalls makes the handler wait for that many authentications;
		// zero makes it wait ten recheck intervals instead.
		waitCalls     int64
		wantMinCalls  int64
		wantMaxCalls  int64
		wantPrincipal domain.PrincipalKind
	}{
		{
			name:          "service token that stays valid is re-checked and kept",
			secret:        testRawToken,
			auth:          newRecheckAuthenticator(math.MaxInt64, nil, 4),
			waitCalls:     4,
			wantMinCalls:  4,
			wantMaxCalls:  math.MaxInt64,
			wantPrincipal: domain.PrincipalServiceToken,
		},
		{
			name:          "pat that stays valid is re-checked and kept",
			secret:        testPATSecret,
			auth:          newRecheckAuthenticator(math.MaxInt64, nil, 4),
			waitCalls:     4,
			wantMinCalls:  4,
			wantMaxCalls:  math.MaxInt64,
			wantPrincipal: domain.PrincipalPAT,
		},
		{
			name:          "bypass without a credential is not re-checked",
			skip:          true,
			auth:          newRecheckAuthenticator(0, invalid, math.MaxInt64),
			wantMinCalls:  0,
			wantMaxCalls:  0,
			wantPrincipal: domain.PrincipalBypass,
		},
		{
			name:          "bypass after a rejected token is not re-checked",
			secret:        testRawToken,
			skip:          true,
			auth:          newRecheckAuthenticator(0, invalid, math.MaxInt64),
			wantMinCalls:  1,
			wantMaxCalls:  1,
			wantPrincipal: domain.PrincipalBypass,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ti := interceptor.NewTokenInterceptor(
				tt.auth,
				interceptor.WithPATs(tt.auth),
				interceptor.WithTokenSkipPermissions(tt.skip),
				interceptor.WithStreamRecheckInterval(testRecheckInterval),
			)

			ctx := t.Context()
			if tt.secret != "" {
				ctx = contextWithEtcdToken(ctx, tt.secret)
			}

			ss := newBlockingServerStream(t, ctx)

			var (
				ctxErr    error
				principal *domain.Principal
			)

			handler := func(_ any, stream grpc.ServerStream) error {
				wait := time.After(10 * testRecheckInterval)
				if tt.waitCalls > 0 {
					wait = time.After(streamDeadline / 2)
				}

				select {
				case <-tt.auth.reached:
				case <-wait:
				}

				ctxErr = stream.Context().Err()
				principal, _ = authctx.PrincipalFromContext(stream.Context())

				return errHandlerDone
			}

			err := runStream(t, ti, ss, handler)

			require.ErrorIs(t, err, errHandlerDone, "the handler's own result is returned")
			require.NoError(t, ctxErr, "the stream context stays live")
			require.NotNil(t, principal)
			assert.Equal(t, tt.wantPrincipal, principal.Kind)

			calls := tt.auth.calls.Load()
			assert.GreaterOrEqual(t, calls, tt.wantMinCalls)
			assert.LessOrEqual(t, calls, tt.wantMaxCalls)
		})
	}
}
