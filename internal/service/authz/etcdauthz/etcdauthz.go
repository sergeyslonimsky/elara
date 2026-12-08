// Package etcdauthz authorizes callers of the etcd-compatible gRPC API by
// routing each principal to the rules of its kind. Kinds never share rules: a
// service token is judged by its own grant (tokenscope), a personal access
// token by its owner's current rights narrowed by its scope (patscope), and
// the two kinds that switch authorization off pass every check.
//
// Before routing, the dispatcher refuses what no rule set should ever be asked
// about: an invalid key range and an action other than read or write. A rule
// set that forgets such a case cannot then let it through.
package etcdauthz

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

//go:generate mockgen -destination=mocks/etcdauthz_mock.go -package=etcdauthz_mock -source=etcdauthz.go

// rules is the rule set of one principal kind. It is asked about the grant of
// that kind only, G, never about a principal: the type is what keeps a token's
// rules from ever seeing a PAT, and the other way round.
type rules[G any] interface {
	AuthorizeRange(ctx context.Context, grant *G, keys domain.KeyRange, action domain.Action) error
	AuthorizeOperation(ctx context.Context, grant *G, op domain.EtcdOperation) error
}

// authorizer is what route hands back: a rule set already bound to the way its
// kind's grant is taken out of a principal.
type authorizer interface {
	AuthorizeRange(ctx context.Context, principal *domain.Principal, keys domain.KeyRange, action domain.Action) error
	AuthorizeOperation(ctx context.Context, principal *domain.Principal, op domain.EtcdOperation) error
}

type Dispatcher struct {
	tokens authorizer
	pats   authorizer // nil when personal access tokens are switched off
}

// New returns a Dispatcher that judges service tokens with tokens and
// personal access tokens with pats. A nil pats refuses every PAT principal,
// which is what a server with personal access tokens switched off wants.
func New(tokens rules[domain.TokenGrant], pats rules[domain.PATGrant]) *Dispatcher {
	d := &Dispatcher{
		tokens: byGrant[domain.TokenGrant]{
			rules: tokens,
			grant: func(p *domain.Principal) *domain.TokenGrant { return p.Token },
		},
	}

	if pats != nil {
		d.pats = byGrant[domain.PATGrant]{
			rules: pats,
			grant: func(p *domain.Principal) *domain.PATGrant { return p.PAT },
		}
	}

	return d
}

func (d *Dispatcher) AuthorizeRange(
	ctx context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	if !keys.IsValid() {
		return fmt.Errorf("%w: %w", domain.ErrForbidden, domain.ErrInvalidKeyRange)
	}

	if action != domain.ActionRead && action != domain.ActionWrite {
		return fmt.Errorf("%w: unsupported action %q", domain.ErrForbidden, action)
	}

	rules, err := d.route(principal)
	if err != nil {
		return err
	}

	return rules.AuthorizeRange(ctx, principal, keys, action)
}

func (d *Dispatcher) AuthorizeOperation(
	ctx context.Context,
	principal *domain.Principal,
	op domain.EtcdOperation,
) error {
	rules, err := d.route(principal)
	if err != nil {
		return err
	}

	return rules.AuthorizeOperation(ctx, principal, op)
}

// route picks the rule set for principal's kind. No principal at all means
// the caller was never authenticated, which fails closed.
//
//nolint:ireturn // the rule set is chosen per kind; that is the point of the dispatcher
func (d *Dispatcher) route(principal *domain.Principal) (authorizer, error) {
	if principal == nil {
		return nil, fmt.Errorf("etcd authorization: %w", domain.ErrUnauthorized)
	}

	switch principal.Kind {
	case domain.PrincipalServiceToken:
		return d.tokens, nil
	case domain.PrincipalPAT:
		if d.pats == nil {
			return nil, fmt.Errorf("%w: personal access tokens are disabled", domain.ErrForbidden)
		}

		return d.pats, nil
	case domain.PrincipalBypass, domain.PrincipalAuthDisabled:
		return allowAll{}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported principal kind %q", domain.ErrForbidden, principal.Kind)
	}
}

// byGrant adapts the rule set of grant type G to principals. route has already
// matched the principal's kind; a principal of that kind without its grant was
// not built by its constructor and is refused.
type byGrant[G any] struct {
	rules rules[G]
	grant func(*domain.Principal) *G
}

func (b byGrant[G]) AuthorizeRange(
	ctx context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	grant := b.grant(principal)
	if grant == nil {
		return fmt.Errorf("%w: principal of kind %q carries no grant", domain.ErrForbidden, principal.Kind)
	}

	return b.rules.AuthorizeRange(ctx, grant, keys, action)
}

func (b byGrant[G]) AuthorizeOperation(
	ctx context.Context,
	principal *domain.Principal,
	op domain.EtcdOperation,
) error {
	grant := b.grant(principal)
	if grant == nil {
		return fmt.Errorf("%w: principal of kind %q carries no grant", domain.ErrForbidden, principal.Kind)
	}

	return b.rules.AuthorizeOperation(ctx, grant, op)
}

// allowAll is the rule set of the kinds that switch authorization off.
type allowAll struct{}

func (allowAll) AuthorizeRange(context.Context, *domain.Principal, domain.KeyRange, domain.Action) error {
	return nil
}

func (allowAll) AuthorizeOperation(_ context.Context, _ *domain.Principal, op domain.EtcdOperation) error {
	switch op {
	case domain.EtcdOpSnapshot:
		// Allowed like everything else while authorization is off: the etcd
		// port is no more restricted than the UI is with its auth off.
		// client.auth.enabled is the one switch for whether the port checks
		// credentials at all.
		return nil
	case domain.EtcdOpLeaseGrant,
		domain.EtcdOpLeaseKeepAlive,
		domain.EtcdOpLeaseRevoke,
		domain.EtcdOpLeaseTimeToLive,
		domain.EtcdOpLeaseList,
		domain.EtcdOpCompact,
		domain.EtcdOpMaintenanceStatus,
		domain.EtcdOpMaintenanceAlarm,
		domain.EtcdOpMemberList,
		domain.EtcdOpHashKV,
		domain.EtcdOpAuthUserList,
		domain.EtcdOpAuthUserGet,
		domain.EtcdOpAuthRoleList,
		domain.EtcdOpAuthRoleGet:
		return nil
	default:
		return fmt.Errorf("%w: unknown operation %q", domain.ErrForbidden, op)
	}
}
