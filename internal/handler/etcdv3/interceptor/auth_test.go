package interceptor_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3/interceptor"
)

const (
	testRawToken   = "elara_testtoken123"
	testInvalidFmt = "notaprefixed_token"
)

func tokenHash(raw string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

// stubTokenLookup is a test double for the token usecase: it admits a known,
// unexpired token and records each admitted use with its IP.
type stubTokenLookup struct {
	mu      sync.Mutex
	tokens  map[string]*domain.Token
	used    []string // hashes whose use was recorded
	usedIPs []string // the IP of each recorded use
}

func newStubTokenLookup(tokens ...*domain.Token) *stubTokenLookup {
	m := make(map[string]*domain.Token, len(tokens))
	for _, p := range tokens {
		m[p.TokenHash] = p
	}

	return &stubTokenLookup{tokens: m}
}

func (s *stubTokenLookup) AuthenticateSecret(_ context.Context, secret, ip string) (*domain.Token, error) {
	hash := tokenHash(secret)

	token, ok := s.tokens[hash]
	if !ok {
		return nil, fmt.Errorf("unknown: %w", domain.ErrInvalidCredential)
	}

	if token.IsExpired() {
		return nil, fmt.Errorf("expired: %w", domain.ErrInvalidCredential)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.used = append(s.used, hash)
	s.usedIPs = append(s.usedIPs, ip)

	return token, nil
}

func (s *stubTokenLookup) updatedHashes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.used...)
}

func (s *stubTokenLookup) recordedIPs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.usedIPs...)
}

func validToken() *domain.Token {
	return &domain.Token{
		ID:         "token-1",
		IssuedBy:   "user@example.com",
		Name:       "test token",
		TokenHash:  tokenHash(testRawToken),
		Namespaces: []string{"prod"},
		Role:       "writer",
		ExpiresAt:  new(time.Now().Add(time.Hour)),
	}
}

func expiredToken() *domain.Token {
	return &domain.Token{
		ID:         "token-expired",
		IssuedBy:   "user@example.com",
		Name:       "expired token",
		TokenHash:  tokenHash(testRawToken),
		Namespaces: []string{"prod"},
		Role:       "writer",
		ExpiresAt:  new(time.Now().Add(-time.Hour)),
	}
}

func contextWithBearer(ctx context.Context, token string) context.Context {
	return metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer "+token))
}

func contextWithEtcdToken(ctx context.Context, token string) context.Context {
	return metadata.NewIncomingContext(ctx, metadata.Pairs(rpctypes.TokenFieldNameGRPC, token))
}

func TestTokenInterceptor_Unary(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		buildCtx    func(context.Context) context.Context
		fullMethod  string
		tokens      []*domain.Token
		errIs       error
		wantCode    codes.Code
		wantUpdated bool
		wantClaims  bool
	}{
		{
			name:        "valid bearer token calls handler and fires update",
			buildCtx:    func(ctx context.Context) context.Context { return contextWithBearer(ctx, testRawToken) },
			tokens:      []*domain.Token{validToken()},
			wantUpdated: true,
			wantClaims:  true,
		},
		{
			name: "metadata without any credential returns user empty",
			buildCtx: func(ctx context.Context) context.Context {
				return metadata.NewIncomingContext(ctx, metadata.Pairs("x-unrelated", "value"))
			},
			errIs: rpctypes.ErrGRPCUserEmpty,
		},
		{
			name: "no metadata in context returns user empty",
			buildCtx: func(ctx context.Context) context.Context {
				return ctx // no metadata attached
			},
			errIs: rpctypes.ErrGRPCUserEmpty,
		},
		{
			name:     "token not found returns unauthenticated",
			buildCtx: func(ctx context.Context) context.Context { return contextWithBearer(ctx, testRawToken) },
			tokens:   []*domain.Token{},
			wantCode: codes.Unauthenticated,
		},
		{
			name:     "expired token returns unauthenticated",
			buildCtx: func(ctx context.Context) context.Context { return contextWithBearer(ctx, testRawToken) },
			tokens:   []*domain.Token{expiredToken()},
			wantCode: codes.Unauthenticated,
		},
		{
			name:     "token without elara_ prefix returns unauthenticated",
			buildCtx: func(ctx context.Context) context.Context { return contextWithBearer(ctx, testInvalidFmt) },
			tokens:   []*domain.Token{validToken()},
			wantCode: codes.Unauthenticated,
		},
		{
			name: "header without Bearer prefix returns unauthenticated",
			buildCtx: func(ctx context.Context) context.Context {
				return metadata.NewIncomingContext(
					ctx,
					metadata.Pairs("authorization", testRawToken),
				)
			},
			tokens:   []*domain.Token{validToken()},
			wantCode: codes.Unauthenticated,
		},
		{
			name:        "valid raw token in etcd token metadata calls handler",
			buildCtx:    func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testRawToken) },
			tokens:      []*domain.Token{validToken()},
			wantUpdated: true,
			wantClaims:  true,
		},
		{
			name: "etcd token metadata takes precedence over bearer",
			buildCtx: func(ctx context.Context) context.Context {
				return metadata.NewIncomingContext(ctx, metadata.Pairs(
					rpctypes.TokenFieldNameGRPC, testRawToken,
					"authorization", "Bearer elara_someothertoken",
				))
			},
			tokens:     []*domain.Token{validToken()},
			wantClaims: true,
		},
		{
			name:     "etcd token metadata without elara_ prefix returns invalid auth token",
			buildCtx: func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testInvalidFmt) },
			tokens:   []*domain.Token{validToken()},
			errIs:    rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:     "unknown etcd token returns invalid auth token",
			buildCtx: func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testRawToken) },
			errIs:    rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:     "expired etcd token returns invalid auth token",
			buildCtx: func(ctx context.Context) context.Context { return contextWithEtcdToken(ctx, testRawToken) },
			tokens:   []*domain.Token{expiredToken()},
			errIs:    rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:     "unknown bearer token returns invalid auth token",
			buildCtx: func(ctx context.Context) context.Context { return contextWithBearer(ctx, testRawToken) },
			errIs:    rpctypes.ErrGRPCInvalidAuthToken,
		},
		{
			name:       "Auth.Authenticate is served without credentials",
			buildCtx:   func(ctx context.Context) context.Context { return ctx },
			fullMethod: etcdserverpb.Auth_Authenticate_FullMethodName,
		},
		{
			name:       "Auth.AuthStatus is served without credentials",
			buildCtx:   func(ctx context.Context) context.Context { return ctx },
			fullMethod: etcdserverpb.Auth_AuthStatus_FullMethodName,
		},
		{
			name:       "other Auth methods still require credentials",
			buildCtx:   func(ctx context.Context) context.Context { return ctx },
			fullMethod: etcdserverpb.Auth_UserList_FullMethodName,
			errIs:      rpctypes.ErrGRPCUserEmpty,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			store := newStubTokenLookup(tc.tokens...)
			i := interceptor.NewTokenInterceptor(store)

			ctx := tc.buildCtx(t.Context())
			var capturedCtx *context.Context
			handler := func(handlerCtx context.Context, req any) (any, error) {
				capturedCtx = &handlerCtx

				return struct{}{}, nil
			}

			_, err := i.Unary()(ctx, struct{}{}, &grpc.UnaryServerInfo{FullMethod: tc.fullMethod}, handler)

			if tc.errIs != nil {
				require.ErrorIs(t, err, tc.errIs)
				assert.Nil(t, capturedCtx, "handler must not run")

				return
			}

			if tc.wantCode != 0 {
				st, ok := status.FromError(err)
				require.True(t, ok)
				assert.Equal(t, tc.wantCode, st.Code())

				return
			}

			require.NoError(t, err)

			if tc.wantClaims {
				require.NotNil(t, capturedCtx)
				principal, ok := authctx.PrincipalFromContext(*capturedCtx)
				require.True(t, ok)
				assert.Equal(t, domain.PrincipalServiceToken, principal.Kind)
				require.NotNil(t, principal.Token)
				assert.Equal(t, "user@example.com", principal.Token.IssuedBy)
			}

			if tc.wantUpdated {
				assert.Equal(t, []string{tokenHash(testRawToken)}, store.updatedHashes())
			}
		})
	}
}

// stubServerStream is a minimal grpc.ServerStream for testing Stream interceptor.
type stubServerStream struct {
	grpc.ServerStream

	ctx context.Context //nolint:containedctx // test helper; context stored to implement ServerStream.Context()
}

func (s *stubServerStream) Context() context.Context { return s.ctx }

func TestTokenInterceptor_Stream(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		buildCtx    func(context.Context) context.Context
		tokens      []*domain.Token
		errIs       error
		wantCode    codes.Code
		wantUpdated bool
		wantClaims  bool
	}{
		{
			name:        "valid bearer token calls streaming handler and fires update",
			buildCtx:    func(ctx context.Context) context.Context { return contextWithBearer(ctx, testRawToken) },
			tokens:      []*domain.Token{validToken()},
			wantUpdated: true,
			wantClaims:  true,
		},
		{
			name:     "missing credentials on stream returns user empty",
			buildCtx: func(ctx context.Context) context.Context { return ctx },
			errIs:    rpctypes.ErrGRPCUserEmpty,
		},
		{
			name:     "expired token on stream returns unauthenticated",
			buildCtx: func(ctx context.Context) context.Context { return contextWithBearer(ctx, testRawToken) },
			tokens:   []*domain.Token{expiredToken()},
			wantCode: codes.Unauthenticated,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			store := newStubTokenLookup(tc.tokens...)
			i := interceptor.NewTokenInterceptor(store)

			ctx := tc.buildCtx(t.Context())
			ss := &stubServerStream{ctx: ctx}

			handlerCalled := false
			var capturedCtx *context.Context
			handler := func(_ any, stream grpc.ServerStream) error {
				handlerCalled = true
				capturedCtx = new(stream.Context())

				return nil
			}

			err := i.Stream()(struct{}{}, ss, &grpc.StreamServerInfo{}, handler)

			if tc.errIs != nil {
				require.ErrorIs(t, err, tc.errIs)
				assert.False(t, handlerCalled)

				return
			}

			if tc.wantCode != 0 {
				st, ok := status.FromError(err)
				require.True(t, ok)
				assert.Equal(t, tc.wantCode, st.Code())
				assert.False(t, handlerCalled)

				return
			}

			require.NoError(t, err)
			assert.True(t, handlerCalled)

			if tc.wantClaims {
				require.NotNil(t, capturedCtx)
				principal, ok := authctx.PrincipalFromContext(*capturedCtx)
				require.True(t, ok)
				assert.Equal(t, domain.PrincipalServiceToken, principal.Kind)
				require.NotNil(t, principal.Token)
				assert.Equal(t, "user@example.com", principal.Token.IssuedBy)
			}

			if tc.wantUpdated {
				assert.Equal(t, []string{tokenHash(testRawToken)}, store.updatedHashes())
			}
		})
	}
}
