package etcdv3

import (
	"context"
	"errors"
	"log/slog"

	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Authorizer decides whether the caller of the etcd-compatible API may do
// something. It receives the principal the interceptor authenticated — nil
// when none was — and dispatches on its kind itself, so the servers here
// never branch on who is calling.
//
// A refusal wraps domain.ErrForbidden with the reason; a caller that was never
// authenticated gets domain.ErrUnauthorized. Range, DeleteRange, every Txn
// compare/op and Watch creation all go through AuthorizeRange, so every RPC
// family scopes a caller identically; an RPC with no key range goes through
// AuthorizeOperation.
type Authorizer interface {
	AuthorizeRange(ctx context.Context, principal *domain.Principal, keys domain.KeyRange, action domain.Action) error
	AuthorizeNamespace(ctx context.Context, principal *domain.Principal, namespace string, action domain.Action) error
	AuthorizeOperation(ctx context.Context, principal *domain.Principal, op domain.EtcdOperation) error
}

// authorizeRange checks the caller in ctx for action over keys. The reason and
// the namespaces involved are logged, not sent (see denied).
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

// authorizeOperation checks the caller in ctx for an RPC with no key range.
func authorizeOperation(ctx context.Context, authz Authorizer, op domain.EtcdOperation) error {
	principal, _ := authctx.PrincipalFromContext(ctx)

	if err := authz.AuthorizeOperation(ctx, principal, op); err != nil {
		return denied(ctx, err, "operation", op)
	}

	return nil
}

// denied converts an Authorizer error into etcd's canonical error, logging the
// reason:
//   - a refusal is ErrGRPCPermissionDenied;
//   - an unauthenticated caller is ErrGRPCUserEmpty, which is what etcd answers
//     a request without credentials, and what makes clientv3 re-run
//     Authenticate when it holds a user and password;
//   - anything else is a failure to decide, not a denial, and is Internal.
func denied(ctx context.Context, err error, attrs ...any) error {
	switch {
	case errors.Is(err, domain.ErrForbidden):
		return permissionDenied(ctx, err.Error(), attrs...)
	case errors.Is(err, domain.ErrUnauthorized):
		slog.InfoContext(ctx, "etcd request without an authenticated principal", attrs...)

		return rpctypes.ErrGRPCUserEmpty
	default:
		return status.Errorf(codes.Internal, "authorize: %v", err)
	}
}
