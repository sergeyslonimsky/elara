package authz_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/authz"
	authz_mock "github.com/sergeyslonimsky/elara/internal/service/authz/mocks"
)

func TestScope_RequireManageUser(t *testing.T) {
	t.Parallel()

	globalUserWrite := func(enf *authz_mock.Mockenforcer, ok bool) {
		enf.EXPECT().
			Enforce("alice", domain.DomainAll, string(domain.ObjectUser), string(domain.ActionWrite)).
			Return(ok, nil)
	}

	tests := []struct {
		name     string
		mockFunc func(*gomock.Controller) *authz.Scope
		errIs    error
		wantErr  string
	}{
		{
			name: "scope and every target permission held",
			mockFunc: func(ctrl *gomock.Controller) *authz.Scope {
				enf := authz_mock.NewMockenforcer(ctrl)
				globalUserWrite(enf, true)
				enf.EXPECT().GetImplicitPermissionsForUser("bob").Return([][]string{
					{"group:devs", "prod", string(domain.ObjectNamespace), string(domain.ActionRead)},
					{"group:devs", "dev", string(domain.ObjectNamespace), string(domain.ActionWrite)},
				}, nil)
				enf.EXPECT().
					Enforce("alice", "dev", string(domain.ObjectNamespace), string(domain.ActionWrite)).
					Return(true, nil)
				enf.EXPECT().
					Enforce("alice", "prod", string(domain.ObjectNamespace), string(domain.ActionRead)).
					Return(true, nil)

				return authz.NewScope(authz.NewPDP(enf), nil, nil)
			},
		},
		{
			name: "target without permissions",
			mockFunc: func(ctrl *gomock.Controller) *authz.Scope {
				enf := authz_mock.NewMockenforcer(ctrl)
				globalUserWrite(enf, true)
				enf.EXPECT().GetImplicitPermissionsForUser("bob").Return(nil, nil)

				return authz.NewScope(authz.NewPDP(enf), nil, nil)
			},
		},
		{
			name: "target holds a permission the actor lacks: anti-escalation",
			mockFunc: func(ctrl *gomock.Controller) *authz.Scope {
				enf := authz_mock.NewMockenforcer(ctrl)
				globalUserWrite(enf, true)
				enf.EXPECT().GetImplicitPermissionsForUser("bob").Return([][]string{
					{"group:superadmin", domain.DomainAll, string(domain.ObjectAll), string(domain.ActionAll)},
				}, nil)
				enf.EXPECT().
					Enforce("alice", domain.DomainAll, string(domain.ObjectAll), string(domain.ActionAll)).
					Return(false, nil)

				return authz.NewScope(authz.NewPDP(enf), nil, nil)
			},
			errIs: domain.ErrPermissionEscalation,
		},
		{
			name: "no user-write scope is forbidden before the escalation check",
			mockFunc: func(ctrl *gomock.Controller) *authz.Scope {
				pap, _, _ := newTestPAP(t)

				enf := authz_mock.NewMockenforcer(ctrl)
				globalUserWrite(enf, false)

				return authz.NewScope(authz.NewPDP(enf), pap, authz_mock.NewMockGroupResolver(ctrl))
			},
			errIs: domain.ErrForbidden,
		},
		{
			name: "listing target permissions fails",
			mockFunc: func(ctrl *gomock.Controller) *authz.Scope {
				enf := authz_mock.NewMockenforcer(ctrl)
				globalUserWrite(enf, true)
				enf.EXPECT().GetImplicitPermissionsForUser("bob").Return(nil, errors.New("casbin down"))

				return authz.NewScope(authz.NewPDP(enf), nil, nil)
			},
			wantErr: "list target permissions: list permissions: casbin down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sut := tt.mockFunc(gomock.NewController(t))

			err := sut.RequireManageUser(t.Context(), "alice", "bob")

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
