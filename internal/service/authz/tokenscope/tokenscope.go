// Package tokenscope authorizes a principal of the etcd-compatible gRPC API
// by the scope it carries — its namespaces and role — rather than by Casbin
// policy. That is the rule for service tokens, whose rights are their own and
// never their issuer's.
package tokenscope

import (
	"context"
	"fmt"
	"slices"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// allNamespaces is the scope entry that grants every namespace.
const allNamespaces = "*"

// Authorizer checks a principal's Scope. A nil principal means authentication
// is disabled, and a bypass principal means authorization is disabled
// (dangerously.skip.permissions); every check passes for both.
type Authorizer struct{}

func New() *Authorizer {
	return &Authorizer{}
}

// AuthorizeRange reports whether principal may perform action over keys.
//
// A range confined to one namespace (see domain.KeyRange.Namespace) needs
// access to that namespace. Any other range may cover namespaces between its
// bounds, which cannot be checked one by one, so it additionally requires an
// unrestricted ("*") scope.
func (a *Authorizer) AuthorizeRange(
	ctx context.Context,
	principal *authctx.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	if ns, ok := keys.Namespace(); ok {
		return a.AuthorizeNamespace(ctx, principal, ns, action)
	}

	if unrestricted(principal) {
		return nil
	}

	if !slices.Contains(principal.Scope.Namespaces, allNamespaces) ||
		!namespaceAllowed(principal.Scope, keys.Start().Namespace, action) {
		return forbidden("range spanning multiple namespaces requires an unrestricted token")
	}

	return nil
}

// AuthorizeNamespace reports whether principal may perform action in
// namespace: the namespace must be in scope, and ActionWrite needs the writer
// role.
func (a *Authorizer) AuthorizeNamespace(
	_ context.Context,
	principal *authctx.Principal,
	namespace string,
	action domain.Action,
) error {
	if unrestricted(principal) || namespaceAllowed(principal.Scope, namespace, action) {
		return nil
	}

	return forbidden("namespace not in token scope")
}

// AuthorizeWriter reports whether principal may write at all, in any
// namespace — for operations that are not scoped to one, such as granting a
// lease.
func (a *Authorizer) AuthorizeWriter(_ context.Context, principal *authctx.Principal) error {
	if unrestricted(principal) || principal.Scope.Role == domain.RoleWriter {
		return nil
	}

	return forbidden("operation requires a writer token")
}

// unrestricted reports whether no authorization applies to principal: auth is
// disabled (nil), or permissions are skipped. The bypass principal carries
// RoleAdmin, which the scope rules deliberately never treat as a writer, so it
// has to be recognised by kind rather than by scope.
func unrestricted(principal *authctx.Principal) bool {
	return principal == nil || principal.Kind == authctx.PrincipalBypass
}

func namespaceAllowed(scope authctx.Scope, namespace string, action domain.Action) bool {
	if !slices.Contains(scope.Namespaces, namespace) && !slices.Contains(scope.Namespaces, allNamespaces) {
		return false
	}

	return action != domain.ActionWrite || scope.Role == domain.RoleWriter
}

func forbidden(reason string) error {
	return fmt.Errorf("%w: %s", domain.ErrForbidden, reason)
}
