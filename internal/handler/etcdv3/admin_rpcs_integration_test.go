//go:build integration

package etcdv3_test

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/authpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// superadminEmail is the suite's bootstrap superadmin, a member of the system
// superadmin group.
var superadminEmail = itest.DefaultPersonas["admin"].Email

// adminRPCs calls every RPC behind the superadmin rule once and returns each
// error, keyed by RPC name.
func adminRPCs(ctx context.Context, cli *clientv3.Client, addr string) map[string]error {
	out := make(map[string]error)

	_, out["UserList"] = cli.UserList(ctx)
	_, out["UserGet"] = cli.UserGet(ctx, superadminEmail)
	_, out["RoleList"] = cli.RoleList(ctx)
	_, out["RoleGet"] = cli.RoleGet(ctx, domain.SystemGroupSuperAdmin)
	_, out["HashKV"] = cli.HashKV(ctx, addr, 0)

	return out
}

// snapshotErr opens a snapshot stream and returns the error of its first read.
func snapshotErr(ctx context.Context, cli *clientv3.Client) error {
	rc, err := cli.Snapshot(ctx)
	if err != nil {
		return err
	}
	_, err = io.ReadAll(rc)
	_ = rc.Close()

	return err
}

// TestIntegration_EtcdAdminRPCs_Access runs HashKV and the read-only Auth RPCs
// through a real clientv3 with each kind of credential: only a PAT whose owner
// holds every permission, through a scope that does not narrow namespaces,
// may call them.
func TestIntegration_EtcdAdminRPCs_Access(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		seed    func(t *testing.T, s *itest.Suite) etcdCredential
		allowed bool
	}{
		{
			name: "superadmin owner, unscoped pat",
			seed: func(t *testing.T, s *itest.Suite) etcdCredential {
				t.Helper()

				pat := s.IssuePAT(t, superadminEmail, domain.PATScope{})

				return etcdCredential{user: superadminEmail, password: pat.Secret}
			},
			allowed: true,
		},
		{
			name: "superadmin owner, read-only pat",
			seed: func(t *testing.T, s *itest.Suite) etcdCredential {
				t.Helper()

				pat := s.IssuePAT(t, superadminEmail, domain.PATScope{ReadOnly: true})

				return etcdCredential{user: superadminEmail, password: pat.Secret}
			},
			allowed: true,
		},
		{
			name: "superadmin owner, namespace-narrowed pat",
			seed: func(t *testing.T, s *itest.Suite) etcdCredential {
				t.Helper()

				pat := s.IssuePAT(t, superadminEmail, domain.PATScope{Namespaces: []string{"prod"}})

				return etcdCredential{user: superadminEmail, password: pat.Secret}
			},
		},
		{
			name: "owner writing every namespace without every permission",
			seed: func(t *testing.T, s *itest.Suite) etcdCredential {
				t.Helper()

				seedPATOwner(t, s, itest.NamespacePerms(patOwnerGroup, readWrite, "*"))
				pat := s.IssuePAT(t, patOwnerEmail, domain.PATScope{})

				return etcdCredential{user: patOwnerEmail, password: pat.Secret}
			},
		},
		{
			name: "service token writing every namespace",
			seed: func(t *testing.T, s *itest.Suite) etcdCredential {
				t.Helper()

				user, raw := seedToken(t, s, "ci-wildcard", "elara_wildcard-secret", []string{"*"})

				return etcdCredential{user: user, password: raw}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			addr := s.StartEtcdWithAuth(t)
			cli := mustLogin(t, addr, tt.seed(t, s))

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			t.Cleanup(cancel)

			for rpc, err := range adminRPCs(ctx, cli, addr) {
				if tt.allowed {
					require.NoError(t, err, rpc)

					continue
				}

				require.ErrorIs(t, err, rpctypes.ErrPermissionDenied, rpc)
			}

			// Snapshot follows the same rule but is not served yet.
			assert.Equal(t, codes.Unimplemented, status.Code(snapshotErr(ctx, cli)))
		})
	}
}

// TestIntegration_EtcdAdminRPCs_Answers checks what a superadmin PAT reads.
func TestIntegration_EtcdAdminRPCs_Answers(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	addr := s.StartEtcdWithAuth(t)

	// A group with namespace permissions: read on prod, read and write on
	// staging, and a permission without an etcd equivalent.
	const group = "etcd-readers"

	require.NoError(t, s.Adapters.AuthGroups.Create(t.Context(), &domain.Group{Name: group, DisplayName: group}))
	perms := append(
		itest.NamespacePerms(group, []domain.Action{domain.ActionRead}, "prod"),
		itest.NamespacePerms(group, readWrite, "staging")...,
	)
	perms = append(perms, itest.GroupPerm{
		Group: group, Object: domain.ObjectUser, Action: domain.ActionRead, Domain: domain.DomainAll,
	})
	s.AddPersona(t, "reader@example.com", group, perms)

	pat := s.IssuePAT(t, superadminEmail, domain.PATScope{})
	cli := mustLogin(t, addr, etcdCredential{user: superadminEmail, password: pat.Secret})

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)

	users, err := cli.UserList(ctx)
	require.NoError(t, err)
	assert.Contains(t, users.Users, superadminEmail)
	assert.Contains(t, users.Users, "reader@example.com")
	assert.IsNonDecreasing(t, users.Users)

	user, err := cli.UserGet(ctx, "  READER@example.com ")
	require.NoError(t, err)
	assert.Equal(t, []string{group}, user.Roles)

	admin, err := cli.UserGet(ctx, superadminEmail)
	require.NoError(t, err)
	assert.Contains(t, admin.Roles, domain.SystemGroupSuperAdmin)

	_, err = cli.UserGet(ctx, "nobody@example.com")
	require.ErrorIs(t, err, rpctypes.ErrUserNotFound)

	roles, err := cli.RoleList(ctx)
	require.NoError(t, err)
	assert.Contains(t, roles.Roles, domain.SystemGroupSuperAdmin)
	assert.Contains(t, roles.Roles, group)
	assert.IsNonDecreasing(t, roles.Roles)

	role, err := cli.RoleGet(ctx, group)
	require.NoError(t, err)
	assert.Equal(t, []permission{
		{typ: authpb.READ, key: "/prod/", end: "/prod0"},
		{typ: authpb.READWRITE, key: "/staging/", end: "/staging0"},
	}, permissions(role.Perm))

	superadmin, err := cli.RoleGet(ctx, domain.SystemGroupSuperAdmin)
	require.NoError(t, err)
	assert.Contains(t, permissions(superadmin.Perm), permission{typ: authpb.READWRITE, key: "\x00", end: "\x00"})

	_, err = cli.RoleGet(ctx, "no-such-group")
	require.ErrorIs(t, err, rpctypes.ErrRoleNotFound)

	// HashKV: stable while nothing is written, different after a write.
	first, err := cli.HashKV(ctx, addr, 0)
	require.NoError(t, err)
	second, err := cli.HashKV(ctx, addr, 0)
	require.NoError(t, err)
	assert.Equal(t, first.Hash, second.Hash)
	assert.Equal(t, first.HashRevision, second.HashRevision)

	put, err := cli.Put(ctx, "/prod/hash.json", `{"v":1}`)
	require.NoError(t, err)

	after, err := cli.HashKV(ctx, addr, 0)
	require.NoError(t, err)
	assert.NotEqual(t, first.Hash, after.Hash)
	assert.Equal(t, put.Header.GetRevision(), after.HashRevision)
	assert.Equal(t, put.Header.GetRevision(), after.CompactRevision)

	// The read-only auth RPCs answer at the current store revision, as etcd does.
	usersAfter, err := cli.UserList(ctx)
	require.NoError(t, err)
	assert.Equal(t, put.Header.GetRevision(), usersAfter.Header.GetRevision())

	rolesAfter, err := cli.RoleList(ctx)
	require.NoError(t, err)
	assert.Equal(t, put.Header.GetRevision(), rolesAfter.Header.GetRevision())

	atCurrent, err := cli.HashKV(ctx, addr, after.HashRevision)
	require.NoError(t, err)
	assert.Equal(t, after.Hash, atCurrent.Hash)

	_, err = cli.HashKV(ctx, addr, after.HashRevision-1)
	require.ErrorIs(t, err, rpctypes.ErrCompacted)

	_, err = cli.HashKV(ctx, addr, after.HashRevision+100)
	require.ErrorIs(t, err, rpctypes.ErrFutureRev)
}

// TestIntegration_EtcdAdminRPCs_OwnerLosesSuperadmin checks that the rule is
// decided at request time: an owner dropped from the superadmin group loses
// these RPCs on the next call, through the same logged-in client.
func TestIntegration_EtcdAdminRPCs_OwnerLosesSuperadmin(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	addr := s.StartEtcdWithAuth(t)

	pat := s.IssuePAT(t, superadminEmail, domain.PATScope{})
	cli := mustLogin(t, addr, etcdCredential{user: superadminEmail, password: pat.Secret})

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)

	for rpc, err := range adminRPCs(ctx, cli, addr) {
		require.NoError(t, err, rpc)
	}

	s.RemoveFromGroup(t, superadminEmail, domain.SystemGroupSuperAdmin)

	for rpc, err := range adminRPCs(ctx, cli, addr) {
		require.ErrorIs(t, err, rpctypes.ErrPermissionDenied, rpc)
	}
}

// TestIntegration_EtcdAdminRPCs_AuthDisabled checks that with client
// authentication off the RPCs answer a caller without credentials, like the
// rest of the port.
func TestIntegration_EtcdAdminRPCs_AuthDisabled(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	addr := cli.Endpoints()[0]

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)

	for rpc, err := range adminRPCs(ctx, cli, addr) {
		require.NoError(t, err, rpc)
	}

	users, err := cli.UserList(ctx)
	require.NoError(t, err)
	assert.Contains(t, users.Users, superadminEmail)

	assert.Equal(t, codes.Unimplemented, status.Code(snapshotErr(ctx, cli)))
}

// permission is an etcd key permission in comparable form.
type permission struct {
	typ authpb.Permission_Type
	key string
	end string
}

func permissions(perms []*authpb.Permission) []permission {
	out := make([]permission, 0, len(perms))
	for _, p := range perms {
		out = append(out, permission{typ: p.GetPermType(), key: string(p.GetKey()), end: string(p.GetRangeEnd())})
	}

	return out
}
