package interceptor

import (
	"context"

	"google.golang.org/grpc"

	auth2 "github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// AuthDisabledInterceptor admits every request as the auth-disabled principal.
// It is installed when client authentication is off, so that "no
// authentication" is a principal the authorizer sees and chooses to allow,
// rather than a missing one it would have to guess about: a request without a
// principal is refused.
type AuthDisabledInterceptor struct{}

func NewAuthDisabledInterceptor() *AuthDisabledInterceptor {
	return &AuthDisabledInterceptor{}
}

func (i *AuthDisabledInterceptor) Unary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		return handler(withAuthDisabled(ctx), req)
	}
}

func (i *AuthDisabledInterceptor) Stream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		return handler(srv, &wrappedStream{ServerStream: ss, ctx: withAuthDisabled(ss.Context())})
	}
}

func withAuthDisabled(ctx context.Context) context.Context {
	return auth2.WithPrincipal(ctx, &domain.Principal{Kind: domain.PrincipalAuthDisabled})
}
