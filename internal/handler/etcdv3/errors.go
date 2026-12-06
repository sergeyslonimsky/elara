package etcdv3

import (
	"context"
	"log/slog"

	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// clientv3 turns a server error into its typed error (rpctypes.ErrPermissionDenied,
// ErrLeaseNotFound, …) by looking the status message up in a table, so any error
// with an etcd equivalent must be that exact canonical value. Details a client
// would otherwise read from the message — the namespace, the lease ID — go to
// the server log instead.

// permissionDenied logs why a request was refused and returns etcd's canonical
// permission error.
func permissionDenied(ctx context.Context, reason string, attrs ...any) error {
	slog.InfoContext(ctx, "etcd permission denied", append([]any{"reason", reason}, attrs...)...)

	return rpctypes.ErrGRPCPermissionDenied
}

// invalidKey reports a key that cannot be decoded into (namespace, path). An
// empty key is etcd's own ErrGRPCEmptyKey; anything else is Elara-specific (the
// key does not name a namespace) and has no canonical equivalent.
func invalidKey(key []byte) error {
	if len(key) == 0 {
		return rpctypes.ErrGRPCEmptyKey
	}

	return status.Errorf(codes.InvalidArgument, "invalid key encoding: %q", string(key))
}
