// Package tokenscope authorizes a service token on the etcd-compatible gRPC
// API by the grant it carries — its namespaces and role — rather than by
// Casbin policy. A service token's rights are its own and never its issuer's.
//
// It accepts service-token principals only. Routing each principal kind to its
// own rules is the caller's job (see etcdauthz); every other kind is refused
// here, so these rules can never leak to a credential they were not written
// for.
package tokenscope

import (
	"context"
	"fmt"
	"slices"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// allNamespaces is the grant entry that covers every namespace.
const allNamespaces = "*"

type Authorizer struct{}

func New() *Authorizer {
	return &Authorizer{}
}

// AuthorizeRange reports whether principal may perform action over keys.
//
// A range confined to one namespace (see domain.KeyRange.Namespace) needs
// access to that namespace. Any other range may cover namespaces between its
// bounds, which cannot be checked one by one, so it additionally requires an
// unrestricted ("*") grant.
//
// Within the namespace, ActionWrite needs the writer role. An invalid range
// and an action other than read or write are refused.
func (a *Authorizer) AuthorizeRange(
	_ context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	grant, err := tokenGrant(principal)
	if err != nil {
		return err
	}

	if !keys.IsValid() {
		return fmt.Errorf("%w: %w", domain.ErrForbidden, domain.ErrInvalidKeyRange)
	}

	if !actionAllowed(grant, action) {
		return forbidden(fmt.Sprintf("action %q not allowed for role %q", action, grant.Role))
	}

	if ns, ok := keys.Namespace(); ok {
		if !slices.Contains(grant.Namespaces, ns) && !slices.Contains(grant.Namespaces, allNamespaces) {
			return forbidden("namespace not in token scope")
		}

		return nil
	}

	if !slices.Contains(grant.Namespaces, allNamespaces) {
		return forbidden("range spanning multiple namespaces requires an unrestricted token")
	}

	return nil
}

// AuthorizeOperation reports whether principal may run an RPC that carries no
// key range. Leases are granted, renewed and revoked only by a writer; the
// read-only cluster RPCs are open to any token; a snapshot copies every
// namespace and is never open to a service token.
func (a *Authorizer) AuthorizeOperation(
	_ context.Context,
	principal *domain.Principal,
	op domain.EtcdOperation,
) error {
	grant, err := tokenGrant(principal)
	if err != nil {
		return err
	}

	switch op {
	case domain.EtcdOpLeaseGrant, domain.EtcdOpLeaseKeepAlive, domain.EtcdOpLeaseRevoke:
		if grant.Role != domain.RoleWriter {
			return forbidden("lease operations require a writer token")
		}

		return nil
	case domain.EtcdOpLeaseTimeToLive,
		domain.EtcdOpLeaseList,
		domain.EtcdOpCompact,
		domain.EtcdOpMaintenanceStatus,
		domain.EtcdOpMaintenanceAlarm,
		domain.EtcdOpMemberList:
		return nil
	case domain.EtcdOpSnapshot:
		return forbidden("snapshot is not available to a service token")
	case domain.EtcdOpHashKV,
		domain.EtcdOpAuthUserList,
		domain.EtcdOpAuthUserGet,
		domain.EtcdOpAuthRoleList,
		domain.EtcdOpAuthRoleGet:
		return forbidden(fmt.Sprintf("%q is not available to a service token", op))
	default:
		return forbidden(fmt.Sprintf("unknown operation %q", op))
	}
}

// tokenGrant returns principal's token grant, refusing any principal that is
// not a service token.
func tokenGrant(principal *domain.Principal) (*domain.TokenGrant, error) {
	if principal == nil || principal.Kind != domain.PrincipalServiceToken || principal.Token == nil {
		return nil, forbidden("not a service token")
	}

	return principal.Token, nil
}

// actionAllowed reports whether grant's role permits action. Anything but a
// read or a write is refused.
func actionAllowed(grant *domain.TokenGrant, action domain.Action) bool {
	switch action {
	case domain.ActionRead:
		return true
	case domain.ActionWrite:
		return grant.Role == domain.RoleWriter
	default:
		return false
	}
}

func forbidden(reason string) error {
	return fmt.Errorf("%w: %s", domain.ErrForbidden, reason)
}
