package interceptor

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// DefaultStreamRecheckInterval is how often an open stream's credential is
// authenticated again when WithStreamRecheckInterval is not given.
const DefaultStreamRecheckInterval = 5 * time.Second

// WithStreamRecheckInterval sets how often a stream admitted with a service
// token or a personal access token authenticates its credential again. A
// non-positive interval keeps DefaultStreamRecheckInterval: re-checking cannot
// be switched off.
func WithStreamRecheckInterval(interval time.Duration) TokenInterceptorOption {
	return func(i *TokenInterceptor) {
		if interval > 0 {
			i.recheckInterval = interval
		}
	}
}

// recheckFailedError is the cause a failed re-check cancels a stream with,
// which tells it from the client going away. status is the gRPC error the
// stream ends with.
type recheckFailedError struct {
	status error
}

func (e *recheckFailedError) Error() string { return e.status.Error() }

// needsRecheck reports whether a stream of principal holds a credential that
// can stop being valid while it is open: a service token (revoked, expired)
// or a PAT (revoked, expired, owner deactivated).
func needsRecheck(principal *domain.Principal) bool {
	if principal == nil {
		return false
	}

	return principal.Kind == domain.PrincipalServiceToken || principal.Kind == domain.PrincipalPAT
}

// serveRechecked runs a stream handler while authenticating the stream's
// credential again every recheck interval, exactly as a new request would be.
//
// A stream's principal is resolved once, when it is admitted; without this a
// Watch would go on delivering events, and a LeaseKeepAlive go on renewing,
// for as long as the client kept the stream open after its credential was
// revoked or expired, or a PAT's owner was deactivated. When a re-check
// fails, the stream's context is cancelled, a Recv the handler is blocked in
// returns, and the stream ends with the error authentication gave — the one
// a new request would get, rpctypes.ErrGRPCInvalidAuthToken for a credential
// that is no longer valid — whatever the handler made of its interruption.
//
// What the credential may do is not re-checked here: the authorizer looks up
// a PAT owner's rights on every check it is asked, and the handlers ask on
// every event and renewal.
//
// ss carries the admitted context: the principal and the incoming metadata
// the credential is read from again.
func (i *TokenInterceptor) serveRechecked(srv any, ss grpc.ServerStream, handler grpc.StreamHandler) error {
	streamCtx, cancel := context.WithCancelCause(ss.Context())
	defer cancel(nil)

	stopRecheck := i.startRecheck(ss, cancel)
	defer stopRecheck()

	stream := &recheckedStream{ServerStream: ss, ctx: streamCtx}

	err := handler(srv, stream)
	if failure := stream.failure(); failure != nil {
		return failure
	}

	return err
}

// startRecheck authenticates the credential carried by ss (the incoming
// metadata of its context) every recheck interval until it fails, which
// cancels the stream with the failure, or until the returned stop is called.
func (i *TokenInterceptor) startRecheck(ss grpc.ServerStream, cancel context.CancelCauseFunc) func() {
	stop := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)

		i.recheckUntilFailure(ss, stop, cancel)
	}()

	return func() {
		close(stop)
		<-done
	}
}

func (i *TokenInterceptor) recheckUntilFailure(
	ss grpc.ServerStream,
	stop <-chan struct{},
	cancel context.CancelCauseFunc,
) {
	ticker := time.NewTicker(i.recheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ss.Context().Done():
			return
		case <-ticker.C:
			if _, err := i.resolve(ss.Context()); err != nil {
				cancel(&recheckFailedError{status: err})

				return
			}
		}
	}
}

// recheckedStream is a stream whose context a failed re-check cancels. Its
// RecvMsg returns as soon as that happens: a handler blocked waiting for the
// client's next message would otherwise keep the stream open until the client
// sent one.
type recheckedStream struct {
	grpc.ServerStream

	//nolint:containedctx //NOSONAR standard gRPC pattern: context stored to override ServerStream.Context()
	ctx context.Context
}

func (s *recheckedStream) Context() context.Context {
	return s.ctx
}

func (s *recheckedStream) RecvMsg(m any) error {
	if err := s.failure(); err != nil {
		return err
	}

	res := make(chan error, 1)

	go func() {
		res <- s.ServerStream.RecvMsg(m)
	}()

	select {
	case err := <-res:
		return err
	case <-s.ctx.Done():
		if err := s.failure(); err != nil {
			// The underlying RecvMsg returns once the handler has and the
			// stream is closed; m is not read again, and no later call
			// starts a second RecvMsg, since the failure is permanent.
			return err
		}

		return <-res
	}
}

func (s *recheckedStream) SendMsg(m any) error {
	if err := s.failure(); err != nil {
		return err
	}

	return s.ServerStream.SendMsg(m) //nolint:wrapcheck // stream errors are terminal, wrapping hides the status
}

// failure returns the gRPC error of a failed re-check, nil while the
// credential still authenticates.
func (s *recheckedStream) failure() error {
	if failure, ok := errors.AsType[*recheckFailedError](context.Cause(s.ctx)); ok {
		return failure.status
	}

	return nil
}
