package etcdv3

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Authorizer decides whether the authenticated caller of the etcd-compatible
// API may act on keys. A refusal wraps domain.ErrForbidden with the reason; a
// nil principal means authentication is disabled.
//
// Range, DeleteRange, every Txn compare/op and Watch creation all go through
// AuthorizeRange, so every RPC family scopes a caller identically.
type Authorizer interface {
	AuthorizeRange(ctx context.Context, principal *authctx.Principal, keys domain.KeyRange, action domain.Action) error
	AuthorizeNamespace(ctx context.Context, principal *authctx.Principal, namespace string, action domain.Action) error
	// AuthorizeWriter checks for an operation that writes but is not scoped to
	// a namespace.
	AuthorizeWriter(ctx context.Context, principal *authctx.Principal) error
}

// authorizeRange checks the caller in ctx for action over keys. A refusal is
// etcd's canonical ErrGRPCPermissionDenied; the reason and the namespaces
// involved are logged, not sent.
func authorizeRange(ctx context.Context, authz Authorizer, keys domain.KeyRange, action domain.Action) error {
	principal, _ := authctx.PrincipalFromContext(ctx)

	err := authz.AuthorizeRange(ctx, principal, keys, action)
	if err == nil {
		return nil
	}

	if ns, ok := keys.Namespace(); ok {
		return denied(ctx, err, "namespace", ns, "action", action)
	}

	end, _ := keys.End()

	return denied(ctx, err, "start_namespace", keys.Start().Namespace, "end_namespace", end.Namespace, "action", action)
}

// authorizeNamespace checks the caller in ctx for action in namespace, the
// way authorizeRange does.
func authorizeNamespace(ctx context.Context, authz Authorizer, namespace string, action domain.Action) error {
	principal, _ := authctx.PrincipalFromContext(ctx)

	if err := authz.AuthorizeNamespace(ctx, principal, namespace, action); err != nil {
		return denied(ctx, err, "namespace", namespace, "action", action)
	}

	return nil
}

// denied converts an Authorizer refusal into etcd's canonical permission
// error, logging the reason. Anything other than a refusal is a failure to
// decide, not a denial.
func denied(ctx context.Context, err error, attrs ...any) error {
	if !errors.Is(err, domain.ErrForbidden) {
		return status.Errorf(codes.Internal, "authorize: %v", err)
	}

	return permissionDenied(ctx, err.Error(), attrs...)
}
