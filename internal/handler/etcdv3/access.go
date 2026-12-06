package etcdv3

import (
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// checkRangeAccess validates that claims permits action over the key range
// produced by SplitRange. It is the single access gate for Range, DeleteRange,
// every Txn compare/op and Watch creation, so all RPC families scope service
// tokens identically.
//
// A single key, or a range whose bounds lie in one namespace, needs access to
// that namespace. Any other range (unbounded, or with bounds in different
// namespaces) may cover namespaces between its bounds, which cannot be checked
// individually, so it additionally requires an unrestricted (wildcard) token.
//
// nil claims means auth is disabled — always allowed.
func checkRangeAccess(claims *authctx.Claims, startNS, endNS string, action domain.Action) error {
	if endNS == "" || endNS == startNS {
		if !namespaceAllowed(claims, startNS, action) {
			return status.Errorf(codes.PermissionDenied, "permission denied for namespace %q", startNS)
		}

		return nil
	}

	if !namespaceAllScoped(claims) || !namespaceAllowed(claims, startNS, action) {
		return status.Errorf(
			codes.PermissionDenied,
			"range spanning multiple namespaces requires an unrestricted token",
		)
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
