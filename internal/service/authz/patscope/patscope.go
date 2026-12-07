// Package patscope authorizes a user's personal access token on the
// etcd-compatible gRPC API: the owner's current Casbin rights, intersected
// with the PAT's scope. A scope only ever narrows; it grants nothing the owner
// does not hold at the moment of the check.
//
// It accepts PAT principals only. Routing each principal kind to its own rules
// is the caller's job (see etcdauthz); every other kind is refused here, so
// these rules can never leak to a credential they were not written for.
//
// Whether the PAT is still usable and its owner still active is checked when
// the request (or stream) is admitted, not here: Casbin does not know user
// status, and a principal is fixed for the life of a stream.
package patscope

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/authz"
)

//go:generate mockgen -destination=mocks/patscope_mock.go -package=patscope_mock -source=patscope.go

// permissions answers what the owner may do with namespaces. It must never
// skip checks: a PAT is only ever admitted with client authentication on.
type permissions interface {
	Has(principal string, perm domain.Permission) bool
	HasNamespace(actor, name string, action domain.Action) bool
	EffectiveNamespaces(actor string, action domain.Action) authz.DomainSet
}

type Authorizer struct {
	perms permissions
}

func New(perms permissions) *Authorizer {
	return &Authorizer{perms: perms}
}

// AuthorizeRange reports whether principal may perform action over keys.
//
// A range confined to one namespace (see domain.KeyRange.Namespace) needs the
// owner to hold action on that namespace and the scope to allow it. Any other
// range may cover namespaces between its bounds, which cannot be checked one
// by one, so it needs the owner to hold action on every namespace ("*") and a
// scope that does not narrow namespaces. A read-only scope refuses writes.
func (a *Authorizer) AuthorizeRange(
	_ context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	grant, err := patGrant(principal)
	if err != nil {
		return err
	}

	if !keys.IsValid() {
		return fmt.Errorf("%w: %w", domain.ErrForbidden, domain.ErrInvalidKeyRange)
	}

	if !grant.Scope.AllowsAction(action) {
		return forbidden(fmt.Sprintf("action %q not allowed by the token scope", action))
	}

	if ns, ok := keys.Namespace(); ok {
		if !grant.Scope.AllowsNamespace(ns) {
			return forbidden("namespace not in token scope")
		}

		if !a.perms.HasNamespace(grant.OwnerID, ns, action) {
			return forbidden(fmt.Sprintf("owner lacks %q on the namespace", action))
		}

		return nil
	}

	if grant.Scope.NarrowsNamespaces() {
		return forbidden("range spanning multiple namespaces requires a scope that does not narrow namespaces")
	}

	if !a.perms.HasNamespace(grant.OwnerID, domain.DomainAll, action) {
		return forbidden(fmt.Sprintf("range spanning multiple namespaces requires %q on every namespace", action))
	}

	return nil
}

// AuthorizeOperation reports whether principal may run an RPC that carries no
// key range. Leases are granted, renewed and revoked only through a scope that
// allows writes, by an owner who can write to a namespace the scope reaches;
// compaction is a write in etcd and follows the same rule; the read-only
// cluster RPCs are open to any PAT; the RPCs that expose the whole store or
// its users and permissions — Snapshot, HashKV, the read-only Auth RPCs —
// need a superadmin-capable PAT.
func (a *Authorizer) AuthorizeOperation(
	_ context.Context,
	principal *domain.Principal,
	op domain.EtcdOperation,
) error {
	grant, err := patGrant(principal)
	if err != nil {
		return err
	}

	switch op {
	case domain.EtcdOpLeaseGrant, domain.EtcdOpLeaseKeepAlive, domain.EtcdOpLeaseRevoke:
		return a.requireWrite(grant, "lease operations require")
	case domain.EtcdOpCompact:
		return a.requireWrite(grant, "compaction requires")
	case domain.EtcdOpLeaseTimeToLive,
		domain.EtcdOpLeaseList,
		domain.EtcdOpMaintenanceStatus,
		domain.EtcdOpMaintenanceAlarm,
		domain.EtcdOpMemberList:
		return nil
	case domain.EtcdOpSnapshot,
		domain.EtcdOpHashKV,
		domain.EtcdOpAuthUserList,
		domain.EtcdOpAuthUserGet,
		domain.EtcdOpAuthRoleList,
		domain.EtcdOpAuthRoleGet:
		return a.requireSuperadmin(grant)
	default:
		return forbidden(fmt.Sprintf("unknown operation %q", op))
	}
}

// requireWrite is the rule for an operation that writes but names no key:
// the scope must allow writes and the owner must be able to write to a
// namespace the scope reaches. what starts the refusal ("compaction requires").
func (a *Authorizer) requireWrite(grant *domain.PATGrant, what string) error {
	if !grant.Scope.AllowsAction(domain.ActionWrite) {
		return forbidden(what + " a scope that allows writes")
	}

	if !a.writesAnyScopedNamespace(grant) {
		return forbidden(what + " write access to a namespace in scope")
	}

	return nil
}

// requireSuperadmin is the rule for the RPCs that reach the whole store or
// its access model. A PAT qualifies when its owner holds every permission on
// every namespace (Enforce(*, *, *)) at the moment of the request, and its
// scope does not narrow namespaces. A read-only scope qualifies: every RPC
// behind this rule only reads.
func (a *Authorizer) requireSuperadmin(grant *domain.PATGrant) error {
	if grant.Scope.NarrowsNamespaces() {
		return forbidden("requires a personal access token whose scope does not narrow namespaces")
	}

	superadmin := domain.Permission{Object: domain.ObjectAll, Action: domain.ActionAll, Domain: domain.DomainAll}
	if !a.perms.Has(grant.OwnerID, superadmin) {
		return forbidden("requires a superadmin owner")
	}

	return nil
}

// writesAnyScopedNamespace reports whether the owner can write to at least one
// namespace the scope reaches. A lease carries no key, so this is the closest
// the write rule can get to it: whoever could not put a key anywhere has no use
// for a lease.
func (a *Authorizer) writesAnyScopedNamespace(grant *domain.PATGrant) bool {
	writable := a.perms.EffectiveNamespaces(grant.OwnerID, domain.ActionWrite)

	if !grant.Scope.NarrowsNamespaces() {
		return writable.Wildcard || len(writable.Explicit) > 0
	}

	for _, ns := range grant.Scope.Namespaces {
		if _, ok := writable.Explicit[ns]; ok || writable.Wildcard {
			return true
		}
	}

	return false
}

// patGrant returns principal's PAT grant, refusing any principal that is not a
// personal access token.
func patGrant(principal *domain.Principal) (*domain.PATGrant, error) {
	if principal == nil || principal.Kind != domain.PrincipalPAT || principal.PAT == nil {
		return nil, forbidden("not a personal access token")
	}

	if principal.PAT.OwnerID == "" {
		return nil, forbidden("personal access token without an owner")
	}

	return principal.PAT, nil
}

func forbidden(reason string) error {
	return fmt.Errorf("%w: %s", domain.ErrForbidden, reason)
}
