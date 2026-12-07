package interceptor

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	auth2 "github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	tokenuc "github.com/sergeyslonimsky/elara/internal/usecase/token"
)

const (
	authorizationHeader = "authorization"
	bearerPrefix        = "Bearer "
	tokenPrefix         = "elara_"
)

type tokenLookup interface {
	GetByHash(ctx context.Context, hash string) (*domain.Token, error)
	UpdateLastUsed(ctx context.Context, tokenHash, ip string, at time.Time) error
}

// patAuthenticator admits a personal access token: valid, not revoked or
// expired, owner active. Credential failures wrap domain.ErrInvalidToken.
type patAuthenticator interface {
	Authenticate(ctx context.Context, secret, ip string) (*domain.Principal, error)
}

// TokenInterceptor validates etcd credentials from gRPC metadata: service
// tokens (elara_…) and, when enabled, personal access tokens (elp_…). The
// prefix alone picks the path, and the two never share logic. Two carriers
// are accepted, both holding the raw credential:
//   - `token: <raw>` — what clientv3 and etcdctl send after Auth.Authenticate
//     (or with clientv3.Config.Token);
//   - `authorization: Bearer <raw>` — the original Elara form.
type TokenInterceptor struct {
	tokens          tokenLookup
	pats            patAuthenticator
	skipPermissions bool
}

type TokenInterceptorOption func(*TokenInterceptor)

func WithTokenSkipPermissions(skip bool) TokenInterceptorOption {
	return func(i *TokenInterceptor) {
		i.skipPermissions = skip
	}
}

// WithPATs admits personal access tokens. Without it an elp_ credential is
// refused like an unknown token.
func WithPATs(pats patAuthenticator) TokenInterceptorOption {
	return func(i *TokenInterceptor) {
		i.pats = pats
	}
}

// NewTokenInterceptor returns a TokenInterceptor that authenticates requests using service tokens.
func NewTokenInterceptor(tokens tokenLookup, opts ...TokenInterceptorOption) *TokenInterceptor {
	i := &TokenInterceptor{tokens: tokens}
	for _, opt := range opts {
		opt(i)
	}

	return i
}

// Unary returns a gRPC unary server interceptor that validates service tokens.
func (i *TokenInterceptor) Unary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		// Authenticate is how a client obtains credentials; it can't require them.
		if info.FullMethod == etcdserverpb.Auth_Authenticate_FullMethodName {
			return handler(ctx, req)
		}

		authedCtx, err := i.authenticate(ctx)
		if err != nil {
			return nil, err
		}

		return handler(authedCtx, req)
	}
}

// Stream returns a gRPC streaming server interceptor that validates service tokens.
func (i *TokenInterceptor) Stream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		authedCtx, err := i.authenticate(ss.Context())
		if err != nil {
			return err
		}

		return handler(srv, &wrappedStream{ServerStream: ss, ctx: authedCtx})
	}
}

func (i *TokenInterceptor) injectBypassPrincipal(ctx context.Context) context.Context {
	return auth2.WithPrincipal(ctx, domain.BypassPrincipal())
}

// authenticate extracts and validates the bearer token, injecting the
// principal into the context.
func (i *TokenInterceptor) authenticate(ctx context.Context) (context.Context, error) {
	rawToken, err := extractRawToken(ctx)
	if err != nil {
		if i.skipPermissions {
			return i.injectBypassPrincipal(ctx), nil
		}

		return ctx, err
	}

	if domain.IsPATSecret(rawToken) {
		return i.authenticatePAT(ctx, rawToken)
	}

	hash := tokenuc.HashRawToken(rawToken)

	token, err := i.tokens.GetByHash(ctx, hash)
	if err != nil {
		if i.skipPermissions {
			return i.injectBypassPrincipal(ctx), nil
		}

		// The etcd-specific message is what makes clientv3 re-run
		// Authenticate; for Bearer callers the code is still Unauthenticated.
		return ctx, rpctypes.ErrGRPCInvalidAuthToken
	}

	if token.IsExpired() {
		if i.skipPermissions {
			return i.injectBypassPrincipal(ctx), nil
		}

		return ctx, rpctypes.ErrGRPCInvalidAuthToken
	}

	peerIP := extractPeerIP(ctx)
	go func() {
		_ = i.tokens.UpdateLastUsed(context.Background(), hash, peerIP, time.Now())
	}()

	// A service token's grant is its own; IssuedBy only attributes it.
	principal := domain.ServiceTokenPrincipal(domain.TokenGrant{
		TokenID:    token.ID,
		Name:       token.Name,
		IssuedBy:   token.IssuedBy,
		Namespaces: token.Namespaces,
		Role:       token.Role,
	})

	return auth2.WithPrincipal(ctx, principal), nil
}

// authenticatePAT admits a personal access token. It runs on every request
// and every stream start, so a revoked PAT or a deactivated owner is refused
// on the next one; a stream already open keeps its principal.
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (i *TokenInterceptor) authenticatePAT(ctx context.Context, secret string) (context.Context, error) {
	if i.pats == nil {
		if i.skipPermissions {
			return i.injectBypassPrincipal(ctx), nil
		}

		return ctx, rpctypes.ErrGRPCInvalidAuthToken
	}

	principal, err := i.pats.Authenticate(ctx, secret, extractPeerHost(ctx))
	if err != nil {
		if i.skipPermissions {
			return i.injectBypassPrincipal(ctx), nil
		}

		if errors.Is(err, domain.ErrInvalidToken) {
			slog.InfoContext(ctx, "etcd pat rejected", "reason", err)

			return ctx, rpctypes.ErrGRPCInvalidAuthToken
		}

		slog.ErrorContext(ctx, "etcd pat authentication failed", "err", err)

		return ctx, status.Error(codes.Internal, "authentication failed")
	}

	return auth2.WithPrincipal(ctx, principal), nil
}

//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func extractRawToken(ctx context.Context) (string, error) {
	// No credentials at all is what etcd answers with ErrGRPCUserEmpty; clientv3
	// reacts to it by re-running Authenticate when it holds a user and password.
	// A malformed Bearer header is Elara-only and has no etcd equivalent.
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", rpctypes.ErrGRPCUserEmpty
	}

	if values := md.Get(rpctypes.TokenFieldNameGRPC); len(values) > 0 && values[0] != "" {
		if !hasCredentialPrefix(values[0]) {
			return "", rpctypes.ErrGRPCInvalidAuthToken
		}

		return values[0], nil
	}

	values := md.Get(authorizationHeader)
	if len(values) == 0 {
		return "", rpctypes.ErrGRPCUserEmpty
	}

	authHeader := values[0]
	if !strings.HasPrefix(authHeader, bearerPrefix) {
		return "", status.Error(codes.Unauthenticated, "invalid authorization header format")
	}

	rawToken := strings.TrimPrefix(authHeader, bearerPrefix)
	if !hasCredentialPrefix(rawToken) {
		return "", status.Error(codes.Unauthenticated, "invalid token format")
	}

	return rawToken, nil
}

// hasCredentialPrefix reports whether raw looks like an etcd credential: a
// service token or a personal access token.
func hasCredentialPrefix(raw string) bool {
	return strings.HasPrefix(raw, tokenPrefix) || domain.IsPATSecret(raw)
}

func extractPeerIP(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return ""
	}

	return p.Addr.String()
}

// extractPeerHost is the caller's address without the port.
func extractPeerHost(ctx context.Context) string {
	addr := extractPeerIP(ctx)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}

	return addr
}

// wrappedStream replaces the context of a gRPC ServerStream.
type wrappedStream struct {
	grpc.ServerStream

	//nolint:containedctx //NOSONAR standard gRPC pattern: context stored to override ServerStream.Context()
	ctx context.Context
}

func (w *wrappedStream) Context() context.Context {
	return w.ctx
}
