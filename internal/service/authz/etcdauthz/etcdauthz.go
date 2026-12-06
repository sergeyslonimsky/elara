// Package etcdauthz authorizes callers of the etcd-compatible gRPC API by
// routing each principal to the rules of its kind. Kinds never share rules: a
// service token is judged by its own grant (tokenscope), and the two kinds
// that switch authorization off pass every check.
package etcdauthz

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

//go:generate mockgen -destination=mocks/etcdauthz_mock.go -package=etcdauthz_mock -source=etcdauthz.go

// authorizer is the rule set of one principal kind.
type authorizer interface {
	AuthorizeRange(ctx context.Context, principal *domain.Principal, keys domain.KeyRange, action domain.Action) error
	AuthorizeNamespace(
		ctx context.Context,
		principal *domain.Principal,
		namespace string,
		action domain.Action,
	) error
	AuthorizeOperation(ctx context.Context, principal *domain.Principal, op domain.EtcdOperation) error
}

type Dispatcher struct {
	tokens authorizer
}

// New returns a Dispatcher that judges service tokens with tokens.
func New(tokens authorizer) *Dispatcher {
	return &Dispatcher{tokens: tokens}
}

func (d *Dispatcher) AuthorizeRange(
	ctx context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	rules, err := d.route(principal)
	if err != nil {
		return err
	}

	return rules.AuthorizeRange(ctx, principal, keys, action)
}

func (d *Dispatcher) AuthorizeNamespace(
	ctx context.Context,
	principal *domain.Principal,
	namespace string,
	action domain.Action,
) error {
	rules, err := d.route(principal)
	if err != nil {
		return err
	}

	return rules.AuthorizeNamespace(ctx, principal, namespace, action)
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
	case domain.PrincipalBypass, domain.PrincipalAuthDisabled:
		return allowAll{}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported principal kind %q", domain.ErrForbidden, principal.Kind)
	}
}

// allowAll is the rule set of the kinds that switch authorization off.
type allowAll struct{}

func (allowAll) AuthorizeRange(context.Context, *domain.Principal, domain.KeyRange, domain.Action) error {
	return nil
}

func (allowAll) AuthorizeNamespace(context.Context, *domain.Principal, string, domain.Action) error {
	return nil
}

func (allowAll) AuthorizeOperation(context.Context, *domain.Principal, domain.EtcdOperation) error {
	return nil
}
