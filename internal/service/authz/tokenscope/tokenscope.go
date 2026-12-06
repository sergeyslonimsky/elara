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
func (a *Authorizer) AuthorizeRange(
	ctx context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	if ns, ok := keys.Namespace(); ok {
		return a.AuthorizeNamespace(ctx, principal, ns, action)
	}

	grant, err := tokenGrant(principal)
	if err != nil {
		return err
	}

	if !slices.Contains(grant.Namespaces, allNamespaces) || !actionAllowed(grant, action) {
		return forbidden("range spanning multiple namespaces requires an unrestricted token")
	}

	return nil
}

// AuthorizeNamespace reports whether principal may perform action in
// namespace: the namespace must be granted, and ActionWrite needs the writer
// role.
func (a *Authorizer) AuthorizeNamespace(
	_ context.Context,
	principal *domain.Principal,
	namespace string,
	action domain.Action,
) error {
	grant, err := tokenGrant(principal)
	if err != nil {
		return err
	}

	if !slices.Contains(grant.Namespaces, namespace) && !slices.Contains(grant.Namespaces, allNamespaces) {
		return forbidden("namespace not in token scope")
	}

	if !actionAllowed(grant, action) {
		return forbidden("write requires a writer token")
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

func actionAllowed(grant *domain.TokenGrant, action domain.Action) bool {
	return action != domain.ActionWrite || grant.Role == domain.RoleWriter
}

func forbidden(reason string) error {
	return fmt.Errorf("%w: %s", domain.ErrForbidden, reason)
}
