package patscope_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/patscope"
	patscope_mock "github.com/sergeyslonimsky/elara/internal/service/authz/patscope/mocks"
)

const ownerID = "00000000-0000-0000-0000-00000000000a"

func patPrincipal(scope domain.PATScope) *domain.Principal {
	return domain.PATPrincipal(domain.PATGrant{
		PATID:      "p1",
		OwnerID:    ownerID,
		OwnerEmail: "owner@example.com",
		Scope:      scope,
	})
}

func TestAuthorizer_AuthorizeRange(t *testing.T) {
	t.Parallel()

	var (
		singleKey = domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})
		wholeNS   = domaintest.NamespaceKeyRange("ns")
		otherKey  = domaintest.SingleKeyRange(domain.KeyRef{Namespace: "other", Path: "/k"})
		crossNS   = domaintest.KeyRangeBetween(
			domain.KeyRef{Namespace: "a", Path: "/"},
			domain.KeyRef{Namespace: "c", Path: "/"})
		fullKeyspace = domaintest.FullKeyRange()
		prefixAll    = domaintest.KeyRangeFrom(domain.KeyRef{Namespace: "ns", Path: "/"})

		unscoped = domain.PATScope{}
		readOnly = domain.PATScope{ReadOnly: true}
		onlyNS   = domain.PATScope{Namespaces: []string{"ns"}}
	)

	tests := []struct {
		name      string
		principal *domain.Principal
		keys      domain.KeyRange
		action    domain.Action
		// mockFunc sets the Casbin answers; a mock with no expectation fails
		// the test when Casbin is asked at all.
		mockFunc func(perms *patscope_mock.Mockpermissions)
		errIs    error
		wantErr  string
	}{
		{
			name:      "nil principal is refused",
			principal: nil,
			keys:      singleKey,
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "not a personal access token",
		},
		{
			name: "service token principal is refused",
			principal: domain.ServiceTokenPrincipal(
				domain.TokenGrant{Namespaces: []string{"*"}, Role: domain.RoleWriter},
			),
			keys:     singleKey,
			action:   domain.ActionRead,
			mockFunc: func(*patscope_mock.Mockpermissions) {},
			errIs:    domain.ErrForbidden,
			wantErr:  "not a personal access token",
		},
		{
			name:      "bypass principal is refused",
			principal: domain.BypassPrincipal(),
			keys:      singleKey,
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "not a personal access token",
		},
		{
			name:      "auth disabled principal is refused",
			principal: domain.AuthDisabledPrincipal(),
			keys:      singleKey,
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "not a personal access token",
		},
		{
			name: "another kind carrying a pat grant is refused",
			principal: &domain.Principal{
				Kind: domain.PrincipalServiceToken,
				PAT:  &domain.PATGrant{PATID: "p1", OwnerID: ownerID},
			},
			keys:     singleKey,
			action:   domain.ActionRead,
			mockFunc: func(*patscope_mock.Mockpermissions) {},
			errIs:    domain.ErrForbidden,
			wantErr:  "not a personal access token",
		},
		{
			name:      "pat kind without a grant is refused",
			principal: &domain.Principal{Kind: domain.PrincipalPAT},
			keys:      singleKey,
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "not a personal access token",
		},
		{
			name:      "pat grant without an owner is refused",
			principal: domain.PATPrincipal(domain.PATGrant{PATID: "p1"}),
			keys:      singleKey,
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "personal access token without an owner",
		},
		{
			name:      "invalid key range is refused",
			principal: patPrincipal(unscoped),
			keys:      domain.KeyRange{},
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrInvalidKeyRange,
		},
		{
			name:      "read-only scope refuses a write without asking casbin",
			principal: patPrincipal(readOnly),
			keys:      singleKey,
			action:    domain.ActionWrite,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   `action "write" not allowed by the token scope`,
		},
		{
			name:      "action all is refused by the scope",
			principal: patPrincipal(unscoped),
			keys:      singleKey,
			action:    domain.ActionAll,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "not allowed by the token scope",
		},
		{
			name:      "read-only scope allows a read the owner holds",
			principal: patPrincipal(readOnly),
			keys:      singleKey,
			action:    domain.ActionRead,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, "ns", domain.ActionRead).Return(true)
			},
		},
		{
			name:      "confined range outside the scope is refused even when the owner holds it",
			principal: patPrincipal(onlyNS),
			keys:      otherKey,
			action:    domain.ActionRead,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, "other", domain.ActionRead).Return(true).AnyTimes()
			},
			errIs:   domain.ErrForbidden,
			wantErr: "namespace not in token scope",
		},
		{
			name:      "confined range in scope is refused when the owner lacks the action",
			principal: patPrincipal(onlyNS),
			keys:      singleKey,
			action:    domain.ActionWrite,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, "ns", domain.ActionWrite).Return(false)
			},
			errIs:   domain.ErrForbidden,
			wantErr: `owner lacks "write" on the namespace`,
		},
		{
			name:      "confined write in scope held by the owner is allowed",
			principal: patPrincipal(onlyNS),
			keys:      singleKey,
			action:    domain.ActionWrite,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, "ns", domain.ActionWrite).Return(true)
			},
		},
		{
			name:      "whole-namespace range asks casbin for that namespace",
			principal: patPrincipal(unscoped),
			keys:      wholeNS,
			action:    domain.ActionRead,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, "ns", domain.ActionRead).Return(true)
			},
		},
		{
			name:      "full keyspace with a namespace-narrowing scope is refused without asking casbin",
			principal: patPrincipal(onlyNS),
			keys:      fullKeyspace,
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "requires a scope that does not narrow namespaces",
		},
		{
			name:      "range open to the end with a namespace-narrowing scope is refused",
			principal: patPrincipal(onlyNS),
			keys:      prefixAll,
			action:    domain.ActionRead,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "requires a scope that does not narrow namespaces",
		},
		{
			name:      "cross-namespace range needs the owner to hold the action everywhere",
			principal: patPrincipal(unscoped),
			keys:      crossNS,
			action:    domain.ActionRead,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, domain.DomainAll, domain.ActionRead).Return(false)
			},
			errIs:   domain.ErrForbidden,
			wantErr: `requires "read" on every namespace`,
		},
		{
			name:      "full keyspace read by an owner holding every namespace is allowed",
			principal: patPrincipal(unscoped),
			keys:      fullKeyspace,
			action:    domain.ActionRead,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, domain.DomainAll, domain.ActionRead).Return(true)
			},
		},
		{
			name:      "full keyspace write by an owner holding every namespace is allowed",
			principal: patPrincipal(unscoped),
			keys:      fullKeyspace,
			action:    domain.ActionWrite,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, domain.DomainAll, domain.ActionWrite).Return(true)
			},
		},
		{
			name:      "full keyspace write through a read-only scope is refused",
			principal: patPrincipal(readOnly),
			keys:      fullKeyspace,
			action:    domain.ActionWrite,
			mockFunc:  func(*patscope_mock.Mockpermissions) {},
			errIs:     domain.ErrForbidden,
			wantErr:   "not allowed by the token scope",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			perms := patscope_mock.NewMockpermissions(gomock.NewController(t))
			tt.mockFunc(perms)

			err := patscope.New(perms).AuthorizeRange(t.Context(), tt.principal, tt.keys, tt.action)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorIs(t, err, domain.ErrForbidden, "every refusal is forbidden")
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}

func TestAuthorizer_AuthorizeOperation(t *testing.T) {
	t.Parallel()

	var (
		unscoped   = domain.PATScope{}
		readOnly   = domain.PATScope{ReadOnly: true}
		onlyNS     = domain.PATScope{Namespaces: []string{"ns"}}
		nsAndOther = domain.PATScope{Namespaces: []string{"ns", "other"}}
	)

	writable := func(perms *patscope_mock.Mockpermissions, set authz.DomainSet) {
		perms.EXPECT().EffectiveNamespaces(ownerID, domain.ActionWrite).Return(set)
	}

	none := func(*patscope_mock.Mockpermissions) {}

	type opCase struct {
		name      string
		principal *domain.Principal
		op        domain.EtcdOperation
		mockFunc  func(perms *patscope_mock.Mockpermissions)
		errIs     error
		wantErr   string
	}

	superadmin := domain.Permission{
		Object: domain.ObjectAll,
		Action: domain.ActionAll,
		Domain: domain.DomainAll,
	}

	// 8 fixed cases, 5 open operations, 3 lease operations × 7 cases,
	// 6 superadmin operations × 4 cases.
	tests := make([]opCase, 0, 8+5+3*7+6*4)
	tests = append(tests, []opCase{
		{
			name:      "nil principal is refused",
			principal: nil,
			op:        domain.EtcdOpMemberList,
			mockFunc:  none,
			errIs:     domain.ErrForbidden,
			wantErr:   "not a personal access token",
		},
		{
			name: "service token principal is refused",
			principal: domain.ServiceTokenPrincipal(
				domain.TokenGrant{Namespaces: []string{"*"}, Role: domain.RoleWriter},
			),
			op:       domain.EtcdOpMemberList,
			mockFunc: none,
			errIs:    domain.ErrForbidden,
			wantErr:  "not a personal access token",
		},
		{
			name:      "pat grant without an owner is refused",
			principal: domain.PATPrincipal(domain.PATGrant{PATID: "p1"}),
			op:        domain.EtcdOpMemberList,
			mockFunc:  none,
			errIs:     domain.ErrForbidden,
			wantErr:   "personal access token without an owner",
		},
		{
			name:      "unknown operation is refused",
			principal: patPrincipal(unscoped),
			op:        domain.EtcdOperation("defrag"),
			mockFunc:  none,
			errIs:     domain.ErrForbidden,
			wantErr:   `unknown operation "defrag"`,
		},
		{
			name:      "compact through a read-only scope is refused without asking casbin",
			principal: patPrincipal(readOnly),
			op:        domain.EtcdOpCompact,
			mockFunc:  none,
			errIs:     domain.ErrForbidden,
			wantErr:   "compaction requires a scope that allows writes",
		},
		{
			name:      "compact by an owner who writes nothing in scope is refused",
			principal: patPrincipal(onlyNS),
			op:        domain.EtcdOpCompact,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				writable(perms, authz.NewDomainSet("elsewhere"))
			},
			errIs:   domain.ErrForbidden,
			wantErr: "compaction requires write access to a namespace in scope",
		},
		{
			name:      "compact by an owner with no writable namespace is refused",
			principal: patPrincipal(unscoped),
			op:        domain.EtcdOpCompact,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				writable(perms, authz.NewDomainSet())
			},
			errIs:   domain.ErrForbidden,
			wantErr: "compaction requires write access to a namespace in scope",
		},
		{
			name:      "compact by an owner writing a scoped namespace is allowed",
			principal: patPrincipal(nsAndOther),
			op:        domain.EtcdOpCompact,
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				writable(perms, authz.NewDomainSet("other"))
			},
		},
	}...)

	// The read-only cluster RPCs are open to any PAT, even a read-only one
	// whose owner can write nowhere: Casbin is never asked.
	for _, op := range []domain.EtcdOperation{
		domain.EtcdOpLeaseTimeToLive,
		domain.EtcdOpLeaseList,
		domain.EtcdOpMaintenanceStatus,
		domain.EtcdOpMaintenanceAlarm,
		domain.EtcdOpMemberList,
	} {
		tests = append(tests, opCase{
			name:      string(op) + " is allowed to a read-only pat",
			principal: patPrincipal(readOnly),
			op:        op,
			mockFunc:  none,
		})
	}

	for _, op := range []domain.EtcdOperation{
		domain.EtcdOpLeaseGrant,
		domain.EtcdOpLeaseKeepAlive,
		domain.EtcdOpLeaseRevoke,
	} {
		tests = append(tests,
			opCase{
				name:      string(op) + " through a read-only scope is refused without asking casbin",
				principal: patPrincipal(readOnly),
				op:        op,
				mockFunc:  none,
				errIs:     domain.ErrForbidden,
				wantErr:   "lease operations require a scope that allows writes",
			},
			opCase{
				name:      string(op) + " by an owner with no writable namespace is refused",
				principal: patPrincipal(unscoped),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					writable(perms, authz.NewDomainSet())
				},
				errIs:   domain.ErrForbidden,
				wantErr: "lease operations require write access to a namespace in scope",
			},
			opCase{
				name:      string(op) + " by an owner writing every namespace is allowed",
				principal: patPrincipal(unscoped),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					writable(perms, authz.NewDomainSet(domain.DomainAll))
				},
			},
			opCase{
				name:      string(op) + " by an owner writing one namespace through an unnarrowed scope is allowed",
				principal: patPrincipal(unscoped),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					writable(perms, authz.NewDomainSet("elsewhere"))
				},
			},
			opCase{
				name:      string(op) + " through a narrowed scope with a wildcard writer is allowed",
				principal: patPrincipal(onlyNS),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					writable(perms, authz.NewDomainSet(domain.DomainAll))
				},
			},
			opCase{
				name:      string(op) + " through a narrowed scope reaching a writable namespace is allowed",
				principal: patPrincipal(nsAndOther),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					writable(perms, authz.NewDomainSet("other"))
				},
			},
			opCase{
				name:      string(op) + " through a narrowed scope missing every writable namespace is refused",
				principal: patPrincipal(onlyNS),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					writable(perms, authz.NewDomainSet("elsewhere"))
				},
				errIs:   domain.ErrForbidden,
				wantErr: "lease operations require write access to a namespace in scope",
			},
		)
	}

	// The RPCs that reach the whole store or its access model need an owner
	// holding every permission on every namespace, through a scope that does
	// not narrow namespaces. A read-only scope qualifies: they only read.
	for _, op := range []domain.EtcdOperation{
		domain.EtcdOpSnapshot,
		domain.EtcdOpHashKV,
		domain.EtcdOpAuthUserList,
		domain.EtcdOpAuthUserGet,
		domain.EtcdOpAuthRoleList,
		domain.EtcdOpAuthRoleGet,
	} {
		tests = append(tests,
			opCase{
				name:      string(op) + " by a superadmin owner through an unscoped pat is allowed",
				principal: patPrincipal(unscoped),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					perms.EXPECT().Has(ownerID, superadmin).Return(true)
				},
			},
			opCase{
				name:      string(op) + " by a superadmin owner through a read-only pat is allowed",
				principal: patPrincipal(readOnly),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					perms.EXPECT().Has(ownerID, superadmin).Return(true)
				},
			},
			opCase{
				name:      string(op) + " through a namespace-narrowed scope is refused without asking casbin",
				principal: patPrincipal(onlyNS),
				op:        op,
				mockFunc:  none,
				errIs:     domain.ErrForbidden,
				wantErr:   "requires a personal access token whose scope does not narrow namespaces",
			},
			opCase{
				name:      string(op) + " by an owner without the superadmin permission is refused",
				principal: patPrincipal(unscoped),
				op:        op,
				mockFunc: func(perms *patscope_mock.Mockpermissions) {
					perms.EXPECT().Has(ownerID, superadmin).Return(false)
				},
				errIs:   domain.ErrForbidden,
				wantErr: "requires a superadmin owner",
			},
		)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			perms := patscope_mock.NewMockpermissions(gomock.NewController(t))
			tt.mockFunc(perms)

			err := patscope.New(perms).AuthorizeOperation(t.Context(), tt.principal, tt.op)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
