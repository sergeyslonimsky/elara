package interceptor_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3/interceptor"
)

const testPATSecret = "elp_testsecret123"

// patCall is one call the interceptor made to the PAT authenticator.
type patCall struct {
	secret string
	ip     string
}

// stubPATAuthenticator is a test double for patAuthenticator, in the style of
// stubTokenLookup: auth.go declares no mock generation for its interfaces.
type stubPATAuthenticator struct {
	principal *domain.Principal
	err       error

	mu    sync.Mutex
	calls []patCall
}

func (s *stubPATAuthenticator) Authenticate(_ context.Context, secret, ip string) (*domain.Principal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.calls = append(s.calls, patCall{secret: secret, ip: ip})

	return s.principal, s.err
}

func (s *stubPATAuthenticator) recorded() []patCall {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]patCall(nil), s.calls...)
}

func withPeer(ctx context.Context) context.Context {
	return peer.NewContext(ctx, &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("10.0.0.5"), Port: 1234}})
}

func TestTokenInterceptor_Unary_PersonalAccessToken(t *testing.T) {
	t.Parallel()

	patPrincipal := domain.PATPrincipal(domain.PATGrant{
		PATID:      "p1",
		OwnerID:    "owner-1",
		OwnerEmail: "alice@example.com",
	})

	tests := []struct {
		name     string
		buildCtx func(context.Context) context.Context
		// pats is the PAT authenticator; nil leaves WithPATs out.
		pats   *stubPATAuthenticator
		skip   bool
		tokens []*domain.Token
		errIs  error
		// wantCode is checked when errIs is nil and the call must fail.
		wantCode codes.Code
		// wantPrincipal is what the handler must see in its context.
		wantPrincipal *domain.Principal
		// wantCalls is what the PAT authenticator must have been asked.
		wantCalls []patCall
	}{
		{
			name:          "pat in the token metadata is admitted with the pat principal",
			buildCtx:      func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testPATSecret) },
			pats:          &stubPATAuthenticator{principal: patPrincipal},
			wantPrincipal: patPrincipal,
			wantCalls:     []patCall{{secret: testPATSecret, ip: ""}},
		},
		{
			name:          "pat in a bearer header is admitted with the pat principal",
			buildCtx:      func(ctx context.Context) context.Context { return contextWithBearer(ctx, testPATSecret) },
			pats:          &stubPATAuthenticator{principal: patPrincipal},
			wantPrincipal: patPrincipal,
			wantCalls:     []patCall{{secret: testPATSecret, ip: ""}},
		},
		{
			name: "peer host is passed without the port",
			buildCtx: func(ctx context.Context) context.Context {
				return withPeer(contextWithEtcdToken(ctx, testPATSecret))
			},
			pats:          &stubPATAuthenticator{principal: patPrincipal},
			wantPrincipal: patPrincipal,
			wantCalls:     []patCall{{secret: testPATSecret, ip: "10.0.0.5"}},
		},
		{
			name: "peer without an address passes an empty host",
			buildCtx: func(ctx context.Context) context.Context {
				return peer.NewContext(contextWithEtcdToken(ctx, testPATSecret), &peer.Peer{})
			},
			pats:          &stubPATAuthenticator{principal: patPrincipal},
			wantPrincipal: patPrincipal,
			wantCalls:     []patCall{{secret: testPATSecret, ip: ""}},
		},
		{
			name:     "pat without WithPATs is an invalid auth token",
			buildCtx: func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testPATSecret) },
			errIs:    rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:          "pat without WithPATs while skipping permissions runs as bypass",
			buildCtx:      func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testPATSecret) },
			skip:          true,
			wantPrincipal: domain.BypassPrincipal(),
		},
		{
			name:     "rejected pat is an invalid auth token",
			buildCtx: func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testPATSecret) },
			pats: &stubPATAuthenticator{
				err: fmt.Errorf("authenticate pat: pat p1 revoked: %w", domain.ErrInvalidCredential),
			},
			errIs:     rpctypes.ErrGRPCInvalidAuthToken,
			wantCalls: []patCall{{secret: testPATSecret, ip: ""}},
		},
		{
			name:      "pat authentication infrastructure failure is internal",
			buildCtx:  func(ctx context.Context) context.Context { return contextWithBearer(ctx, testPATSecret) },
			pats:      &stubPATAuthenticator{err: errors.New("db down")},
			wantCode:  codes.Internal,
			wantCalls: []patCall{{secret: testPATSecret, ip: ""}},
		},
		{
			name:     "rejected pat while skipping permissions runs as bypass",
			buildCtx: func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testPATSecret) },
			pats: &stubPATAuthenticator{
				err: fmt.Errorf("authenticate pat: %w", domain.ErrInvalidCredential),
			},
			skip:          true,
			wantPrincipal: domain.BypassPrincipal(),
			wantCalls:     []patCall{{secret: testPATSecret, ip: ""}},
		},
		{
			name:     "service token still goes to the token lookup with pats on",
			buildCtx: func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testRawToken) },
			pats:     &stubPATAuthenticator{principal: patPrincipal},
			tokens:   []*domain.Token{validToken()},
			wantPrincipal: domain.ServiceTokenPrincipal(domain.TokenGrant{
				TokenID:    "token-1",
				Name:       "test token",
				IssuedBy:   "user@example.com",
				Namespaces: []string{"prod"},
				Role:       "writer",
			}),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			opts := []interceptor.TokenInterceptorOption{interceptor.WithTokenSkipPermissions(tc.skip)}
			if tc.pats != nil {
				opts = append(opts, interceptor.WithPATs(tc.pats))
			}

			i := interceptor.NewTokenInterceptor(newStubTokenLookup(tc.tokens...), opts...)

			var capturedCtx *context.Context
			handler := func(handlerCtx context.Context, _ any) (any, error) {
				capturedCtx = &handlerCtx

				return struct{}{}, nil
			}

			_, err := i.Unary()(tc.buildCtx(t.Context()), struct{}{}, &grpc.UnaryServerInfo{}, handler)

			if tc.pats != nil {
				assert.Equal(t, tc.wantCalls, tc.pats.recorded())
			}

			if tc.errIs != nil {
				require.ErrorIs(t, err, tc.errIs)
				assert.Nil(t, capturedCtx, "handler must not run")

				return
			}
			if tc.wantCode != codes.OK {
				require.Error(t, err)
				assert.Equal(t, tc.wantCode, status.Code(err))
				assert.NotContains(t, err.Error(), "db down", "internal detail must not leak")
				assert.Nil(t, capturedCtx, "handler must not run")

				return
			}
			require.NoError(t, err)
			require.NotNil(t, capturedCtx)

			principal, ok := authctx.PrincipalFromContext(*capturedCtx)
			require.True(t, ok)
			assert.Equal(t, tc.wantPrincipal, principal)
		})
	}
}

// A stream is admitted the same way, once, at its start.
func TestTokenInterceptor_Stream_PersonalAccessToken(t *testing.T) {
	t.Parallel()

	patPrincipal := domain.PATPrincipal(domain.PATGrant{PATID: "p1", OwnerID: "owner-1"})

	tests := []struct {
		name          string
		pats          *stubPATAuthenticator
		errIs         error
		wantPrincipal *domain.Principal
	}{
		{
			name:          "pat is admitted with the pat principal",
			pats:          &stubPATAuthenticator{principal: patPrincipal},
			wantPrincipal: patPrincipal,
		},
		{
			name:  "rejected pat does not start the stream",
			pats:  &stubPATAuthenticator{err: fmt.Errorf("owner is deactivated: %w", domain.ErrInvalidCredential)},
			errIs: rpctypes.ErrGRPCInvalidAuthToken,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			i := interceptor.NewTokenInterceptor(newStubTokenLookup(), interceptor.WithPATs(tc.pats))
			ss := &stubServerStream{ctx: withPeer(contextWithEtcdToken(t.Context(), testPATSecret))}

			var capturedCtx *context.Context
			handler := func(_ any, stream grpc.ServerStream) error {
				capturedCtx = new(stream.Context())

				return nil
			}

			err := i.Stream()(struct{}{}, ss, &grpc.StreamServerInfo{}, handler)

			assert.Equal(t, []patCall{{secret: testPATSecret, ip: "10.0.0.5"}}, tc.pats.recorded())

			if tc.errIs != nil {
				require.ErrorIs(t, err, tc.errIs)
				assert.Nil(t, capturedCtx, "handler must not run")

				return
			}
			require.NoError(t, err)
			require.NotNil(t, capturedCtx)

			principal, ok := authctx.PrincipalFromContext(*capturedCtx)
			require.True(t, ok)
			assert.Equal(t, tc.wantPrincipal, principal)
		})
	}
}
