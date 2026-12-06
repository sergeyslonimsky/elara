package authctx

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

type (
	principalKey struct{}
	userKey      struct{}
	sessionKey   struct{}
)

// WithPrincipal stores the etcd-compatible gRPC API's authenticated caller in
// context, distinct from WithSession's user-session path (UI/ConnectRPC).
// Both are live, not old-vs-new: use WithSession/UserFromContext for the
// session path.
func WithPrincipal(ctx context.Context, principal *domain.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, principal)
}

// PrincipalFromContext returns the principal stored by WithPrincipal. v2
// handlers should call UserFromContext / AuthInfoFromContext instead.
func PrincipalFromContext(ctx context.Context) (*domain.Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(*domain.Principal)

	return principal, ok
}

// WithSession stores the authenticated domain.Session and domain.User in context.
// Called by the session-based AuthInterceptor (EL-49).
func WithSession(ctx context.Context, sess *domain.Session, user *domain.User) context.Context {
	ctx = context.WithValue(ctx, sessionKey{}, sess)
	ctx = context.WithValue(ctx, userKey{}, user)

	return ctx
}

// SessionFromContext returns the *domain.Session injected by the session-based interceptor.
func SessionFromContext(ctx context.Context) (*domain.Session, bool) {
	sess, ok := ctx.Value(sessionKey{}).(*domain.Session)

	return sess, ok
}

// UserFromContext returns the *domain.User injected by the session-based interceptor.
func UserFromContext(ctx context.Context) (*domain.User, bool) {
	user, ok := ctx.Value(userKey{}).(*domain.User)

	return user, ok
}

// AuthInfoFromContext resolves the session user (UI/ConnectRPC path) as a
// domain.AuthInfo. It never answers for an etcd principal: a service token
// is not a user, and its issuer's identity must not stand in for one in an
// authorization decision (authz.Require* runs on this). Etcd authorization
// goes through the etcd Authorizer, which reads PrincipalFromContext.
func AuthInfoFromContext(ctx context.Context) (domain.AuthInfo, error) {
	user, ok := UserFromContext(ctx)
	if !ok {
		return domain.AuthInfo{}, domain.ErrUnauthorized
	}

	return domain.AuthInfo{
		UserID: user.ID.String(),
		Email:  user.Email,
		Name:   user.DisplayName,
	}, nil
}
