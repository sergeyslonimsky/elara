//go:build integration

// Reads at a revision the store cannot answer, through clientv3 against the
// real etcd-compatible gRPC server: above the current revision fails with
// etcd's future-revision error, below the compacted one with its compacted
// error, and inside a Txn either fails the whole Txn, writes included.
package etcdv3_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// compactAtCurrent compacts the suite's store at its current revision and
// returns that revision. The integration suite does not run the startup
// migration, so running it here is what sets the compacted revision.
func compactAtCurrent(t *testing.T, s *itest.Suite, cli *clientv3.Client) int64 {
	t.Helper()

	_, err := s.Adapters.ConfigRepo.MigrateRevisionRecords(t.Context())
	require.NoError(t, err)

	resp, err := cli.Get(t.Context(), "/prod/rrb-probe.json")
	require.NoError(t, err)

	return resp.Header.GetRevision()
}

func TestIntegration_RangeRevisionBounds_FutureRevision(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	p, err := cli.Put(ctx, "/prod/rrb-future.json", "v1")
	require.NoError(t, err)

	_, err = cli.Get(ctx, "/prod/rrb-future.json", clientv3.WithRev(p.Header.GetRevision()+5))
	require.ErrorIs(t, err, rpctypes.ErrFutureRev)

	resp, err := cli.Get(ctx, "/prod/rrb-future.json", clientv3.WithRev(p.Header.GetRevision()))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key:            "/prod/rrb-future.json",
		Value:          "v1",
		Version:        1,
		CreateRevision: p.Header.GetRevision(),
		ModRevision:    p.Header.GetRevision(),
	}}, kvsAtRev(resp))
}

func TestIntegration_RangeRevisionBounds_Compacted(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/rrb-compacted.json"

	_, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)
	p2, err := cli.Put(ctx, key, "v2")
	require.NoError(t, err)

	compact := compactAtCurrent(t, s, cli)

	_, err = cli.Put(ctx, key, "v3")
	require.NoError(t, err)

	_, err = cli.Get(ctx, key, clientv3.WithRev(compact-1))
	require.ErrorIs(t, err, rpctypes.ErrCompacted)

	resp, err := cli.Get(ctx, key, clientv3.WithRev(compact))
	require.NoError(t, err)
	require.Len(t, resp.Kvs, 1)
	assert.Equal(t, "v2", string(resp.Kvs[0].GetValue()))
	assert.Equal(t, p2.Header.GetRevision(), resp.Kvs[0].GetModRevision())
}

func TestIntegration_RangeRevisionBounds_TxnFutureRevisionRollsBack(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const (
		written = "/prod/rrb-txn-written.json"
		read    = "/prod/rrb-txn-read.json"
	)

	p, err := cli.Put(ctx, read, "r")
	require.NoError(t, err)

	before := p.Header.GetRevision()

	_, err = cli.Txn(ctx).Then(
		clientv3.OpPut(written, "x"),
		clientv3.OpGet(read, clientv3.WithRev(before+5)),
	).Commit()
	require.ErrorIs(t, err, rpctypes.ErrFutureRev)

	resp, err := cli.Get(ctx, written)
	require.NoError(t, err)
	assert.Empty(t, resp.Kvs, "the put of a failed Txn is rolled back")
	assert.Equal(t, before, resp.Header.GetRevision(), "a failed Txn does not advance the revision")
}

func TestIntegration_RangeRevisionBounds_TxnCompactedRevision(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/rrb-txn-compacted.json"

	_, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)

	compact := compactAtCurrent(t, s, cli)

	_, err = cli.Txn(ctx).Then(clientv3.OpGet(key, clientv3.WithRev(compact-1))).Commit()
	require.ErrorIs(t, err, rpctypes.ErrCompacted)
}
