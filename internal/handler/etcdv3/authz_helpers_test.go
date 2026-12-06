package etcdv3_test

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

// testAuthz is the production authorizer with one test convenience: a request
// carrying no principal is judged as auth disabled. That is what the
// interceptor in front of these servers would make of it with authentication
// off, and it keeps the many tests that are not about authorization free of
// principal plumbing. Failing closed on a missing principal is covered by the
// dispatcher's own tests and by the seam tests.
func testAuthz() etcdv3.Authorizer {
	return authDisabledByDefault{next: etcdauthz.New(tokenscope.New())}
}

type authDisabledByDefault struct {
	next etcdv3.Authorizer
}

func (a authDisabledByDefault) AuthorizeRange(
	ctx context.Context,
	principal *domain.Principal,
	keys domain.KeyRange,
	action domain.Action,
) error {
	return a.next.AuthorizeRange(ctx, orAuthDisabled(principal), keys, action)
}

func (a authDisabledByDefault) AuthorizeNamespace(
	ctx context.Context,
	principal *domain.Principal,
	namespace string,
	action domain.Action,
) error {
	return a.next.AuthorizeNamespace(ctx, orAuthDisabled(principal), namespace, action)
}

func (a authDisabledByDefault) AuthorizeOperation(
	ctx context.Context,
	principal *domain.Principal,
	op domain.EtcdOperation,
) error {
	return a.next.AuthorizeOperation(ctx, orAuthDisabled(principal), op)
}

func orAuthDisabled(principal *domain.Principal) *domain.Principal {
	if principal == nil {
		return &domain.Principal{Kind: domain.PrincipalAuthDisabled}
	}

	return principal
}

// scoped is a service-token principal confined to namespaces with role.
func scoped(namespaces []string, role domain.Role) *domain.Principal {
	return &domain.Principal{
		Kind:  domain.PrincipalServiceToken,
		Token: &domain.TokenGrant{Namespaces: namespaces, Role: role},
	}
}
