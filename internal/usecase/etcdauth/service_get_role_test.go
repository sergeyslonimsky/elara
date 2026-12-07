package etcdauth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/usecase/etcdauth"
)

func TestService_RolePermissions(t *testing.T) {
	t.Parallel()

	ns := func(name string) string { return domain.NamespaceResourcePrefix + name }

	// group answers the lookup of group "devs" and its permission rules.
	group := func(ctx context.Context, m mocks, rules ...domain.Permission) {
		txCtx := inReadTx(ctx, m)
		m.groups.EXPECT().Get(txCtx, "devs").Return(&domain.Group{Name: "devs"}, nil)
		m.access.EXPECT().GroupPermissions("devs").Return(rules)
	}

	tests := []struct {
		name     string
		role     string
		mockFunc func(ctx context.Context, m mocks)
		errIs    error
		wantErr  string
		want     []etcdauth.RolePermission
	}{
		{
			name: "namespace read is READ",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(
					ctx,
					m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionRead, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{{Namespace: "prod"}},
		},
		{
			name: "namespace write is READWRITE",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(
					ctx,
					m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionWrite, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{{Namespace: "prod", Write: true}},
		},
		{
			name: "every action is READWRITE",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(
					ctx,
					m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionAll, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{{Namespace: "prod", Write: true}},
		},
		{
			name: "read and write on one namespace merge into READWRITE",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(ctx, m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionRead, Domain: ns("prod")},
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionWrite, Domain: ns("prod")},
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionRead, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{{Namespace: "prod", Write: true}},
		},
		{
			name: "write before read still merges into READWRITE",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(ctx, m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionWrite, Domain: ns("prod")},
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionRead, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{{Namespace: "prod", Write: true}},
		},
		{
			name: "every namespace is the whole key space, sorted first",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(
					ctx,
					m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionWrite, Domain: ns("zeta")},
					domain.Permission{
						Object: domain.ObjectNamespace,
						Action: domain.ActionRead,
						Domain: domain.DomainAll,
					},
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionRead, Domain: ns("alpha")},
				)
			},
			want: []etcdauth.RolePermission{
				{AllNamespaces: true},
				{Namespace: "alpha"},
				{Namespace: "zeta", Write: true},
			},
		},
		{
			name: "every object counts as namespace",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(ctx, m,
					domain.Permission{Object: domain.ObjectAll, Action: domain.ActionAll, Domain: domain.DomainAll},
					domain.Permission{Object: domain.ObjectAll, Action: domain.ActionRead, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{
				{AllNamespaces: true, Write: true},
				{Namespace: "prod"},
			},
		},
		{
			name: "objects other than namespaces are left out",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(ctx, m,
					domain.Permission{Object: domain.ObjectUser, Action: domain.ActionAll, Domain: domain.DomainAll},
					domain.Permission{Object: domain.ObjectGroup, Action: domain.ActionWrite, Domain: domain.DomainAll},
					domain.Permission{Object: domain.ObjectToken, Action: domain.ActionRead, Domain: ns("prod")},
					domain.Permission{Object: domain.ObjectPolicy, Action: domain.ActionAll, Domain: domain.DomainAll},
					domain.Permission{Object: domain.ObjectWebhook, Action: domain.ActionAll, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{},
		},
		{
			name: "create and delete actions are left out",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(
					ctx,
					m,
					domain.Permission{
						Object: domain.ObjectNamespace,
						Action: domain.ActionCreate,
						Domain: domain.DomainAll,
					},
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionDelete, Domain: ns("prod")},
				)
			},
			want: []etcdauth.RolePermission{},
		},
		{
			name: "namespace domain with an empty name is left out",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(
					ctx,
					m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionWrite, Domain: ns("")},
				)
			},
			want: []etcdauth.RolePermission{},
		},
		{
			name: "non-namespace domain is left out",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(ctx, m,
					domain.Permission{Object: domain.ObjectNamespace, Action: domain.ActionWrite, Domain: "prod"},
					domain.Permission{Object: domain.ObjectAll, Action: domain.ActionAll, Domain: "group:devs"},
				)
			},
			want: []etcdauth.RolePermission{},
		},
		{
			name: "group without rules",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				group(ctx, m)
			},
			want: []etcdauth.RolePermission{},
		},
		{
			name: "unknown group from storage is not found",
			role: "ghosts",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.groups.EXPECT().Get(txCtx, "ghosts").Return(nil, storage.ErrResourceNotFound)
			},
			errIs: domain.ErrNotFound,
		},
		{
			name: "unknown group from domain is not found",
			role: "ghosts",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.groups.EXPECT().Get(txCtx, "ghosts").Return(nil, domain.ErrNotFound)
			},
			wantErr: `etcd auth: role "ghosts": not found`,
		},
		{
			name: "group lookup failure",
			role: "devs",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.groups.EXPECT().Get(txCtx, "devs").Return(nil, errors.New("disk"))
			},
			wantErr: "etcd auth: get group: disk",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t)
			ctx := t.Context()
			tt.mockFunc(ctx, m)

			got, err := svc.RolePermissions(ctx, tt.role)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
