package etcdauthz_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	etcdauthz_mock "github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz/mocks"
)

func TestDispatcher(t *testing.T) {
	t.Parallel()

	token := &domain.Principal{
		Kind:  domain.PrincipalServiceToken,
		Token: &domain.TokenGrant{Namespaces: []string{"ns"}, Role: domain.RoleReader},
	}
	keys := domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})
	tokenVerdict := errors.New("token rules verdict")

	tests := []struct {
		name      string
		principal *domain.Principal
		// tokens is set when the call must reach the token rules, which answer
		// with tokenVerdict.
		tokens bool
		errIs  error
	}{
		{name: "no principal fails closed", errIs: domain.ErrUnauthorized},
		{
			name:      "service token goes to the token rules",
			principal: token,
			tokens:    true,
			errIs:     tokenVerdict,
		},
		{name: "bypass passes", principal: &domain.Principal{Kind: domain.PrincipalBypass}},
		{name: "auth disabled passes", principal: &domain.Principal{Kind: domain.PrincipalAuthDisabled}},
		{
			name:      "unknown kind is refused",
			principal: &domain.Principal{Kind: domain.PrincipalKind("personal_access_token")},
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "zero kind is refused",
			principal: &domain.Principal{},
			errIs:     domain.ErrForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			rules := etcdauthz_mock.NewMockauthorizer(ctrl)

			if tt.tokens {
				rules.EXPECT().AuthorizeRange(gomock.Any(), tt.principal, keys, domain.ActionRead).Return(tokenVerdict)
				rules.EXPECT().
					AuthorizeNamespace(gomock.Any(), tt.principal, "ns", domain.ActionWrite).
					Return(tokenVerdict)
				rules.EXPECT().
					AuthorizeOperation(gomock.Any(), tt.principal, domain.EtcdOpSnapshot).
					Return(tokenVerdict)
			}

			d := etcdauthz.New(rules)

			for _, err := range []error{
				d.AuthorizeRange(t.Context(), tt.principal, keys, domain.ActionRead),
				d.AuthorizeNamespace(t.Context(), tt.principal, "ns", domain.ActionWrite),
				d.AuthorizeOperation(t.Context(), tt.principal, domain.EtcdOpSnapshot),
			} {
				if tt.errIs != nil {
					require.ErrorIs(t, err, tt.errIs)

					continue
				}

				require.NoError(t, err)
			}
		})
	}
}
