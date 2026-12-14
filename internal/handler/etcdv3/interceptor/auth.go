package interceptor

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	auth2 "github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3/internal/grpcpeer"
)

const (
	authorizationHeader = "authorization"
	bearerPrefix        = "Bearer "
	tokenPrefix         = "elara_"
)

// tokenAuthenticator admits a service token by its raw secret: it exists and
// has not expired. Credential failures wrap domain.ErrInvalidCredential.
type tokenAuthenticator interface {
	AuthenticateSecret(ctx context.Context, secret, ip string) (*domain.Token, error)
}

// patAuthenticator admits a personal access token: valid, not revoked or
// expired, owner active. Credential failures wrap domain.ErrInvalidCredential.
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
//
// A stream admitted with either credential authenticates it again every
// recheck interval for as long as it stays open (see serveRechecked).
type TokenInterceptor struct {
	tokens          tokenAuthenticator
	pats            patAuthenticator
	skipPermissions bool
	recheckInterval time.Duration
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
func NewTokenInterceptor(tokens tokenAuthenticator, opts ...TokenInterceptorOption) *TokenInterceptor {
	i := &TokenInterceptor{tokens: tokens, recheckInterval: DefaultStreamRecheckInterval}
	for _, opt := range opts {
		opt(i)
	}

	return i
}

// Unary returns a gRPC unary server interceptor that validates service tokens.
func (i *TokenInterceptor) Unary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		// Authenticate is how a client obtains credentials, and AuthStatus how
		// it learns whether it needs them; neither can require them.
		if info.FullMethod == etcdserverpb.Auth_Authenticate_FullMethodName ||
			info.FullMethod == etcdserverpb.Auth_AuthStatus_FullMethodName {
			return handler(ctx, req)
		}

		authedCtx, err := i.authenticate(ctx)
		if err != nil {
			return nil, err
		}

		return handler(authedCtx, req)
	}
}

// Stream returns a gRPC streaming server interceptor that validates service
// tokens and PATs when the stream opens, and again while it stays open.
func (i *TokenInterceptor) Stream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		authedCtx, principal, err := i.admit(ss.Context())
		if err != nil {
			return err
		}

		authed := &wrappedStream{ServerStream: ss, ctx: authedCtx}
		if !needsRecheck(principal) {
			return handler(srv, authed)
		}

		return i.serveRechecked(srv, authed, handler)
	}
}

// authenticate extracts and validates the bearer token, injecting the
// principal into the context.
func (i *TokenInterceptor) authenticate(ctx context.Context) (context.Context, error) {
	ctx, _, err := i.admit(ctx)

	return ctx, err
}

// admit is authenticate that also returns the principal it injected.
func (i *TokenInterceptor) admit(ctx context.Context) (context.Context, *domain.Principal, error) {
	principal, err := i.resolve(ctx)
	if err != nil {
		return ctx, nil, err
	}

	return auth2.WithPrincipal(ctx, principal), principal, nil
}

// resolve extracts and validates the bearer token and returns the principal
// it authenticates as.
func (i *TokenInterceptor) resolve(ctx context.Context) (*domain.Principal, error) {
	rawToken, err := extractRawToken(ctx)
	if err != nil {
		if i.skipPermissions {
			return domain.BypassPrincipal(), nil
		}

		return nil, err
	}

	if domain.IsPATSecret(rawToken) {
		return i.authenticatePAT(ctx, rawToken)
	}

	token, err := i.tokens.AuthenticateSecret(ctx, rawToken, grpcpeer.Host(ctx))
	if err != nil {
		if i.skipPermissions {
			return domain.BypassPrincipal(), nil
		}

		// The etcd-specific message is what makes clientv3 re-run
		// Authenticate; for Bearer callers the code is still Unauthenticated.
		return nil, rpctypes.ErrGRPCInvalidAuthToken
	}

	// A service token's grant is its own; IssuedBy only attributes it.
	return domain.ServiceTokenPrincipal(domain.TokenGrant{
		TokenID:    token.ID,
		Name:       token.Name,
		IssuedBy:   token.IssuedBy,
		Namespaces: token.Namespaces,
		Role:       token.Role,
	}), nil
}

// authenticatePAT admits a personal access token. It runs on every request,
// every stream start and every stream re-check, so a revoked PAT or a
// deactivated owner is refused on the next one, and an open stream ends
// within a recheck interval.
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (i *TokenInterceptor) authenticatePAT(ctx context.Context, secret string) (*domain.Principal, error) {
	if i.pats == nil {
		if i.skipPermissions {
			return domain.BypassPrincipal(), nil
		}

		return nil, rpctypes.ErrGRPCInvalidAuthToken
	}

	principal, err := i.pats.Authenticate(ctx, secret, grpcpeer.Host(ctx))
	if err != nil {
		if i.skipPermissions {
			return domain.BypassPrincipal(), nil
		}

		if errors.Is(err, domain.ErrInvalidCredential) {
			slog.InfoContext(ctx, "etcd pat rejected", "reason", err)

			return nil, rpctypes.ErrGRPCInvalidAuthToken
		}

		slog.ErrorContext(ctx, "etcd pat authentication failed", "err", err)

		return nil, status.Error(codes.Internal, "authentication failed")
	}

	return principal, nil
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

// wrappedStream replaces the context of a gRPC ServerStream.
type wrappedStream struct {
	grpc.ServerStream

	//nolint:containedctx //NOSONAR standard gRPC pattern: context stored to override ServerStream.Context()
	ctx context.Context
}

func (w *wrappedStream) Context() context.Context {
	return w.ctx
}
