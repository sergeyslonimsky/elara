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

func tokenPrincipal() *domain.Principal {
	return domain.ServiceTokenPrincipal(domain.TokenGrant{Namespaces: []string{"ns"}, Role: domain.RoleReader})
}

func TestDispatcher_Routes(t *testing.T) {
	t.Parallel()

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
			principal: tokenPrincipal(),
			tokens:    true,
			errIs:     tokenVerdict,
		},
		{name: "bypass passes", principal: domain.BypassPrincipal()},
		{name: "auth disabled passes", principal: domain.AuthDisabledPrincipal()},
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
			rules := etcdauthz_mock.NewMockrules[domain.TokenGrant](ctrl)

			if tt.tokens {
				rules.EXPECT().
					AuthorizeRange(gomock.Any(), tt.principal.Token, keys, domain.ActionRead).
					Return(tokenVerdict)
				rules.EXPECT().
					AuthorizeOperation(gomock.Any(), tt.principal.Token, domain.EtcdOpMemberList).
					Return(tokenVerdict)
			}

			d := etcdauthz.New(rules, nil)

			for _, err := range []error{
				d.AuthorizeRange(t.Context(), tt.principal, keys, domain.ActionRead),
				d.AuthorizeOperation(t.Context(), tt.principal, domain.EtcdOpMemberList),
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

// What no rule set should ever be asked about is refused before routing, so
// even the kinds that switch authorization off cannot let it through.
func TestDispatcher_RefusesBeforeRouting(t *testing.T) {
	t.Parallel()

	valid := domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})

	tests := []struct {
		name   string
		keys   domain.KeyRange
		action domain.Action
		errIs  error
	}{
		{
			name:   "invalid key range",
			keys:   domain.KeyRange{},
			action: domain.ActionRead,
			errIs:  domain.ErrInvalidKeyRange,
		},
		{name: "action all", keys: valid, action: domain.ActionAll, errIs: domain.ErrForbidden},
		{name: "empty action", keys: valid, action: "", errIs: domain.ErrForbidden},
		{name: "unknown action", keys: valid, action: "delete", errIs: domain.ErrForbidden},
	}

	for _, tt := range tests {
		for _, principal := range []*domain.Principal{
			nil,
			tokenPrincipal(),
			domain.BypassPrincipal(),
			domain.AuthDisabledPrincipal(),
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				// No expectation: gomock fails the test if the rules are asked.
				d := etcdauthz.New(etcdauthz_mock.NewMockrules[domain.TokenGrant](gomock.NewController(t)), nil)

				err := d.AuthorizeRange(t.Context(), principal, tt.keys, tt.action)
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorIs(t, err, domain.ErrForbidden)
			})
		}
	}
}

func TestDispatcher_OperationsWithAuthorizationOff(t *testing.T) {
	t.Parallel()

	d := etcdauthz.New(etcdauthz_mock.NewMockrules[domain.TokenGrant](gomock.NewController(t)), nil)

	for _, principal := range []*domain.Principal{domain.BypassPrincipal(), domain.AuthDisabledPrincipal()} {
		for _, op := range []domain.EtcdOperation{
			domain.EtcdOpLeaseGrant, domain.EtcdOpLeaseKeepAlive, domain.EtcdOpLeaseRevoke,
			domain.EtcdOpLeaseTimeToLive, domain.EtcdOpLeaseList, domain.EtcdOpCompact,
			domain.EtcdOpMaintenanceStatus, domain.EtcdOpMaintenanceAlarm, domain.EtcdOpMemberList,
			domain.EtcdOpSnapshot, domain.EtcdOpHashKV,
			domain.EtcdOpAuthUserList, domain.EtcdOpAuthUserGet,
			domain.EtcdOpAuthRoleList, domain.EtcdOpAuthRoleGet,
		} {
			require.NoError(t, d.AuthorizeOperation(t.Context(), principal, op), "%s %s", principal.Kind, op)
		}

		require.ErrorIs(t, d.AuthorizeOperation(t.Context(), principal, "defrag"), domain.ErrForbidden,
			"an unknown operation is refused even with authorization off")
	}
}
