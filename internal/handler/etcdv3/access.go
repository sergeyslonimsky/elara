package etcdv3

import (
	"context"
	"slices"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// checkRangeAccess validates that claims permits action over kr. It is the
// single access gate for Range, DeleteRange,
// every Txn compare/op and Watch creation, so all RPC families scope service
// tokens identically.
//
// A single key, or a range whose bounds lie in one namespace, needs access to
// that namespace. Any other range (unbounded, or with bounds in different
// namespaces) may cover namespaces between its bounds, which cannot be checked
// individually, so it additionally requires an unrestricted (wildcard) token.
//
// A refusal is etcd's canonical ErrGRPCPermissionDenied; the namespaces
// involved are logged, not sent.
//
// nil claims means auth is disabled — always allowed.
func checkRangeAccess(
	ctx context.Context,
	claims *authctx.Claims,
	kr domain.KeyRange,
	action domain.Action,
) error {
	if ns, ok := kr.Namespace(); ok {
		if !namespaceAllowed(claims, ns, action) {
			return permissionDenied(ctx, "namespace not in token scope",
				"namespace", ns, "action", action)
		}

		return nil
	}

	startNS := kr.Start().Namespace

	if !namespaceAllScoped(claims) || !namespaceAllowed(claims, startNS, action) {
		end, _ := kr.End()

		return permissionDenied(ctx, "range spanning multiple namespaces requires an unrestricted token",
			"start_namespace", startNS, "end_namespace", end.Namespace, "action", action)
	}

	return nil
}

// namespaceAllowed reports whether claims grants action-level access to
// namespace: the namespace must be in scope and ActionWrite needs the writer
// role. It answers for one namespace only; ranges go through checkRangeAccess.
//
// nil claims means auth is disabled — always allowed.
func namespaceAllowed(claims *authctx.Claims, namespace string, action domain.Action) bool {
	if claims == nil {
		return true
	}

	allowedNS := false

	for _, ns := range claims.Namespaces {
		if ns == namespace || ns == "*" {
			allowedNS = true

			break
		}
	}

	if !allowedNS {
		return false
	}

	if action == domain.ActionWrite && domain.Role(claims.Role) != domain.RoleWriter {
		return false
	}

	return true
}

// namespaceAllScoped reports whether claims grants access to every namespace
// (a wildcard service token). checkRangeAccess requires it for ranges that are
// not confined to a single namespace.
//
// nil claims means auth is disabled — always allowed.
func namespaceAllScoped(claims *authctx.Claims) bool {
	if claims == nil {
		return true
	}

	return slices.Contains(claims.Namespaces, "*")
}
