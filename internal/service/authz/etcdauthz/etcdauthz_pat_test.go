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

func patPrincipal() *domain.Principal {
	return domain.PATPrincipal(domain.PATGrant{PATID: "p1", OwnerID: "owner-1"})
}

// Each kind reaches only its own rule set: a PAT never touches the token rules
// and a service token never touches the PAT rules.
func TestDispatcher_RoutesByKind(t *testing.T) {
	t.Parallel()

	keys := domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})
	tokenVerdict := errors.New("token rules verdict")
	patVerdict := errors.New("pat rules verdict")

	type rules struct {
		tokens *etcdauthz_mock.Mockrules[domain.TokenGrant]
		pats   *etcdauthz_mock.Mockrules[domain.PATGrant]
	}

	tests := []struct {
		name      string
		principal *domain.Principal
		// mockFunc builds the dispatcher; a rule set with no expectation fails
		// the test when it is asked at all.
		mockFunc func(r rules, principal *domain.Principal) *etcdauthz.Dispatcher
		errIs    error
		wantErr  string
	}{
		{
			name:      "pat goes to the pat rules only",
			principal: patPrincipal(),
			mockFunc: func(r rules, principal *domain.Principal) *etcdauthz.Dispatcher {
				r.pats.EXPECT().AuthorizeRange(gomock.Any(), principal.PAT, keys, domain.ActionWrite).Return(patVerdict)
				r.pats.EXPECT().
					AuthorizeOperation(gomock.Any(), principal.PAT, domain.EtcdOpLeaseGrant).
					Return(patVerdict)

				return etcdauthz.New(r.tokens, r.pats)
			},
			errIs: patVerdict,
		},
		{
			name:      "pat allowed by the pat rules passes",
			principal: patPrincipal(),
			mockFunc: func(r rules, principal *domain.Principal) *etcdauthz.Dispatcher {
				r.pats.EXPECT().AuthorizeRange(gomock.Any(), principal.PAT, keys, domain.ActionWrite).Return(nil)
				r.pats.EXPECT().AuthorizeOperation(gomock.Any(), principal.PAT, domain.EtcdOpLeaseGrant).Return(nil)

				return etcdauthz.New(r.tokens, r.pats)
			},
		},
		{
			name:      "service token goes to the token rules only",
			principal: tokenPrincipal(),
			mockFunc: func(r rules, principal *domain.Principal) *etcdauthz.Dispatcher {
				r.tokens.EXPECT().
					AuthorizeRange(gomock.Any(), principal.Token, keys, domain.ActionWrite).
					Return(tokenVerdict)
				r.tokens.EXPECT().
					AuthorizeOperation(gomock.Any(), principal.Token, domain.EtcdOpLeaseGrant).
					Return(tokenVerdict)

				return etcdauthz.New(r.tokens, r.pats)
			},
			errIs: tokenVerdict,
		},
		{
			name:      "pat is refused when personal access tokens are disabled",
			principal: patPrincipal(),
			mockFunc: func(r rules, _ *domain.Principal) *etcdauthz.Dispatcher {
				return etcdauthz.New(r.tokens, nil)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "personal access tokens are disabled",
		},
		{
			name:      "pat kind without a grant is refused without asking the pat rules",
			principal: &domain.Principal{Kind: domain.PrincipalPAT},
			mockFunc: func(r rules, _ *domain.Principal) *etcdauthz.Dispatcher {
				return etcdauthz.New(r.tokens, r.pats)
			},
			errIs:   domain.ErrForbidden,
			wantErr: `principal of kind "pat" carries no grant`,
		},
		{
			name:      "service token kind without a grant is refused without asking the token rules",
			principal: &domain.Principal{Kind: domain.PrincipalServiceToken},
			mockFunc: func(r rules, _ *domain.Principal) *etcdauthz.Dispatcher {
				return etcdauthz.New(r.tokens, r.pats)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "carries no grant",
		},
		{
			name: "service token kind carrying only a pat grant is refused without asking either rule set",
			principal: &domain.Principal{
				Kind: domain.PrincipalServiceToken,
				PAT:  &domain.PATGrant{PATID: "p1", OwnerID: "owner-1"},
			},
			mockFunc: func(r rules, _ *domain.Principal) *etcdauthz.Dispatcher {
				return etcdauthz.New(r.tokens, r.pats)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "carries no grant",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			d := tt.mockFunc(rules{
				tokens: etcdauthz_mock.NewMockrules[domain.TokenGrant](ctrl),
				pats:   etcdauthz_mock.NewMockrules[domain.PATGrant](ctrl),
			}, tt.principal)

			for _, err := range []error{
				d.AuthorizeRange(t.Context(), tt.principal, keys, domain.ActionWrite),
				d.AuthorizeOperation(t.Context(), tt.principal, domain.EtcdOpLeaseGrant),
			} {
				if tt.errIs != nil {
					require.ErrorIs(t, err, tt.errIs)
					require.ErrorContains(t, err, tt.wantErr)

					continue
				}

				require.NoError(t, err)
			}
		})
	}
}

// A PAT is refused before routing on what no rule set should be asked about.
func TestDispatcher_RefusesPATBeforeRouting(t *testing.T) {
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			d := etcdauthz.New(
				etcdauthz_mock.NewMockrules[domain.TokenGrant](ctrl),
				etcdauthz_mock.NewMockrules[domain.PATGrant](ctrl),
			)

			err := d.AuthorizeRange(t.Context(), patPrincipal(), tt.keys, tt.action)
			require.ErrorIs(t, err, tt.errIs)
			require.ErrorIs(t, err, domain.ErrForbidden)
		})
	}
}
