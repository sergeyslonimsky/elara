//go:build integration

package etcdv3_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// TestIntegration_Lease_ScopedTokenCannotActOnAnotherNamespacesKeys pins that a
// lease is only as reachable as the keys it holds: a writer token scoped to
// namespace a, knowing nothing but the lease ID, can neither revoke (which
// would delete the key in b) nor keep alive (which would keep it from
// expiring) a lease an unrestricted token attached a key in b to — nor read
// its TTL, which says when that key will disappear.
func TestIntegration_Lease_ScopedTokenCannotActOnAnotherNamespacesKeys(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	addr := s.StartEtcdWithAuth(t)
	_, adminRaw := seedToken(t, s, "ci-wildcard", "elara_integration-wildcard", []string{"*"})
	_, scopedRaw := seedToken(t, s, "ci-scoped-a", "elara_integration-scoped-a", []string{"a"})
	ctx := t.Context()

	admin, err := newAuthClient(t, clientv3.Config{Endpoints: []string{addr}, Token: adminRaw})
	require.NoError(t, err)

	grant, err := admin.Grant(ctx, 60)
	require.NoError(t, err)

	const key = "/b/leased.json"

	_, err = admin.Put(ctx, key, `{"v":1}`, clientv3.WithLease(grant.ID))
	require.NoError(t, err)

	scoped, err := newAuthClient(t, clientv3.Config{Endpoints: []string{addr}, Token: scopedRaw})
	require.NoError(t, err)

	_, err = scoped.Revoke(ctx, grant.ID)
	require.ErrorIs(t, err, rpctypes.ErrPermissionDenied, "revoke")

	_, err = scoped.KeepAliveOnce(ctx, grant.ID)
	require.ErrorIs(t, err, rpctypes.ErrPermissionDenied, "keepalive")

	_, err = scoped.TimeToLive(ctx, grant.ID)
	require.ErrorIs(t, err, rpctypes.ErrPermissionDenied, "ttl without keys")

	// The refused revoke rolled back whole: the key in b and the lease survive.
	got, err := admin.Get(ctx, key)
	require.NoError(t, err)
	require.Len(t, got.Kvs, 1, "a refused revoke deletes nothing")
	assert.Equal(t, int64(grant.ID), got.Kvs[0].GetLease())

	ttl, err := admin.TimeToLive(ctx, grant.ID, clientv3.WithAttachedKeys())
	require.NoError(t, err)
	assert.Positive(t, ttl.TTL, "the lease itself was not revoked")
	require.Len(t, ttl.Keys, 1)
	assert.Equal(t, key, string(ttl.Keys[0]))

	// The unrestricted token still may: the refusal was the scope, not the lease.
	_, err = admin.Revoke(ctx, grant.ID)
	require.NoError(t, err)

	got, err = admin.Get(ctx, key)
	require.NoError(t, err)
	assert.Empty(t, got.Kvs, "revoke deletes the key")
}
