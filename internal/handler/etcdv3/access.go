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
// authenticated gets domain.ErrUnauthorized. Every key an RPC touches goes
// through AuthorizeRange — a single key as a single-key range — so every RPC
// family scopes a caller identically and a rule can look at the path, not
// only the namespace. An RPC with no key range goes through
// AuthorizeOperation.
//
// The principal is fixed when a request or stream is admitted; a watch or a
// keep-alive stream keeps the one it started with. Whether its credential is
// still valid (revoked, expired, a PAT owner deactivated) is authentication,
// re-checked for an open stream by the interceptor at a bounded interval;
// whether its rights changed is the authorizer's, which looks them up on
// every check — which is why the servers ask per event and per renewal, not
// only when a stream opens.
type Authorizer interface {
	AuthorizeRange(ctx context.Context, principal *domain.Principal, keys domain.KeyRange, action domain.Action) error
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

// authorizeKey checks the caller in ctx for action on the single key ref.
func authorizeKey(ctx context.Context, authz Authorizer, ref domain.KeyRef, action domain.Action) error {
	keys, err := domain.SingleKeyRange(ref)
	if err != nil {
		return denied(ctx, err, "namespace", ref.Namespace, "action", action)
	}

	return authorizeRange(ctx, authz, keys, action)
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
//   - anything else is a failure to decide, not a denial, and is Internal with
//     a fixed message: the cause is logged, never sent.
//
// A request reaching a handler without a principal means an interceptor is
// missing — a wiring bug, not a client mistake — so it is logged as an error.
func denied(ctx context.Context, err error, attrs ...any) error {
	switch {
	case errors.Is(err, domain.ErrForbidden):
		return permissionDenied(ctx, err.Error(), attrs...)
	case errors.Is(err, domain.ErrUnauthorized):
		slog.ErrorContext(ctx, "etcd request reached a handler without an authenticated principal",
			append([]any{"error", err}, attrs...)...)

		return rpctypes.ErrGRPCUserEmpty
	default:
		slog.ErrorContext(ctx, "etcd authorization failed", append([]any{"error", err}, attrs...)...)

		return status.Errorf(codes.Internal, "etcdserver: authorization failed")
	}
}
