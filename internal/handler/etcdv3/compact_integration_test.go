//go:build integration

// Compact through clientv3 against the real etcd-compatible gRPC server: it
// answers etcd's errors for a revision above the current one or at or below
// the compacted one, and otherwise succeeds without discarding anything —
// history is bounded by the server's retention window only. Unlike etcd, a
// repeated Compact at the same revision succeeds again, since the compacted
// revision never moves.
package etcdv3_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

func TestIntegration_Compact_FutureRevision(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	p, err := cli.Put(ctx, "/prod/compact-future.json", "v1")
	require.NoError(t, err)

	_, err = cli.Compact(ctx, p.Header.GetRevision()+5)
	require.ErrorIs(t, err, rpctypes.ErrFutureRev)

	_, err = cli.Compact(ctx, p.Header.GetRevision()+5, clientv3.WithCompactPhysical())
	require.ErrorIs(t, err, rpctypes.ErrFutureRev, "physical gets the same answer")
}

func TestIntegration_Compact_KeepsHistory(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/compact-keeps.json"

	p1, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)
	p2, err := cli.Put(ctx, key, "v2")
	require.NoError(t, err)
	p3, err := cli.Put(ctx, key, "v3")
	require.NoError(t, err)

	before, err := s.Adapters.ConfigRepo.RevisionBounds(ctx)
	require.NoError(t, err)

	target := p2.Header.GetRevision()

	for _, tc := range []struct {
		name string
		opts []clientv3.CompactOption
	}{
		{name: "first compact"},
		{name: "repeated at the same revision"},
		{name: "physical", opts: []clientv3.CompactOption{clientv3.WithCompactPhysical()}},
	} {
		resp, err := cli.Compact(ctx, target, tc.opts...)
		require.NoError(t, err, tc.name)
		assert.Equal(t, p3.Header.GetRevision(), resp.Header.GetRevision(), "%s answers the current revision", tc.name)
	}

	after, err := s.Adapters.ConfigRepo.RevisionBounds(ctx)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a client's Compact never moves the compacted revision")

	old, err := cli.Get(ctx, key, clientv3.WithRev(p1.Header.GetRevision()))
	require.NoError(t, err, "a read below the compact revision still succeeds")
	require.Len(t, old.Kvs, 1)
	assert.Equal(t, "v1", string(old.Kvs[0].GetValue()))
}

func TestIntegration_Compact_AtOrBelowCompacted(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/compact-compacted.json"

	_, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)
	_, err = cli.Put(ctx, key, "v2")
	require.NoError(t, err)

	compact := compactAtCurrent(t, s, cli)

	p3, err := cli.Put(ctx, key, "v3")
	require.NoError(t, err)

	for _, tc := range []struct {
		name string
		rev  int64
		opts []clientv3.CompactOption
	}{
		{name: "at the compacted revision", rev: compact},
		{name: "below the compacted revision", rev: compact - 1},
		{name: "physical below", rev: compact - 1, opts: []clientv3.CompactOption{clientv3.WithCompactPhysical()}},
	} {
		_, err := cli.Compact(ctx, tc.rev, tc.opts...)
		require.ErrorIs(t, err, rpctypes.ErrCompacted, tc.name)
	}

	resp, err := cli.Compact(ctx, compact+1)
	require.NoError(t, err, "just above the compacted revision succeeds")
	assert.Equal(t, p3.Header.GetRevision(), resp.Header.GetRevision())
}
