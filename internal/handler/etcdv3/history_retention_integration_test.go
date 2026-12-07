//go:build integration

// History retention through clientv3 against the real etcd-compatible gRPC
// server: with a window of N revisions the background pruner compacts the
// store to current-N, reads and watches below it fail as compacted, and
// everything from the compacted revision on still answers.
package etcdv3_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

func TestIntegration_HistoryRetention_PrunesBelowWindow(t *testing.T) {
	t.Parallel()

	const retain = 5

	s := newRetentionSuite(t, retain)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const (
		cold = "/prod/hr-cold.json"
		gone = "/prod/hr-gone.json"
		hot  = "/prod/hr-hot.json"
	)

	pc, err := cli.Put(ctx, cold, "c1")
	require.NoError(t, err)

	_, err = cli.Put(ctx, gone, "g1")
	require.NoError(t, err)
	_, err = cli.Delete(ctx, gone)
	require.NoError(t, err)

	hotAt := map[int64]string{}

	var current int64

	for i := 1; i <= 12; i++ {
		p, err := cli.Put(ctx, hot, fmt.Sprintf("v%d", i))
		require.NoError(t, err)

		current = p.Header.GetRevision()
		hotAt[current] = fmt.Sprintf("v%d", i)
	}

	compact := current - retain
	awaitCompacted(t, s, compact)

	// Pruning finishes after the boundary moves: the hot key keeps its record
	// at the compacted revision plus the ones above it.
	require.Eventually(t, func() bool {
		records, err := s.Adapters.ConfigRepo.ListKeyRevisions(ctx, "prod", "/hr-hot.json")

		return err == nil && len(records) == retain+1
	}, 10*time.Second, 10*time.Millisecond, "the hot key's superseded records are pruned")

	_, err = cli.Get(ctx, hot, clientv3.WithRev(compact-1))
	require.ErrorIs(t, err, rpctypes.ErrCompacted)

	atCompact, err := cli.Get(ctx, hot, clientv3.WithRev(compact))
	require.NoError(t, err)
	require.Len(t, atCompact.Kvs, 1)
	assert.Equal(t, hotAt[compact], string(atCompact.Kvs[0].GetValue()))
	assert.Equal(t, compact, atCompact.Kvs[0].GetModRevision())

	now, err := cli.Get(ctx, hot)
	require.NoError(t, err)
	require.Len(t, now.Kvs, 1)
	assert.Equal(t, "v12", string(now.Kvs[0].GetValue()))

	coldAtCompact, err := cli.Get(ctx, cold, clientv3.WithRev(compact))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key:            cold,
		Value:          "c1",
		Version:        1,
		CreateRevision: pc.Header.GetRevision(),
		ModRevision:    pc.Header.GetRevision(),
	}}, kvsAtRev(coldAtCompact), "a rarely written key stays readable at the compacted revision")

	goneAtCompact, err := cli.Get(ctx, gone, clientv3.WithRev(compact))
	require.NoError(t, err)
	assert.Empty(t, goneAtCompact.Kvs, "a key deleted below the boundary is gone")

	watch := cli.Watch(ctx, hot, clientv3.WithRev(compact-1))

	select {
	case resp, ok := <-watch:
		require.True(t, ok, "the compacted watch must report why it ends")
		assert.True(t, resp.Canceled)
		assert.Equal(t, compact, resp.CompactRevision)
		require.ErrorIs(t, resp.Err(), rpctypes.ErrCompacted)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the compacted watch to be cancelled")
	}
}

func TestIntegration_HistoryRetention_Unlimited(t *testing.T) {
	t.Parallel()

	s := newRetentionSuite(t, 0)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/hr-unlimited.json"

	first, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)

	for i := 2; i <= 12; i++ {
		_, err := cli.Put(ctx, key, fmt.Sprintf("v%d", i))
		require.NoError(t, err)
	}

	// The worker ticks every 20ms in the suite; many ticks must change nothing.
	require.Never(t, func() bool {
		bounds, err := s.Adapters.ConfigRepo.RevisionBounds(ctx)

		return err != nil || bounds.Compacted != 0
	}, 300*time.Millisecond, 20*time.Millisecond, "a zero window never compacts")

	resp, err := cli.Get(ctx, key, clientv3.WithRev(first.Header.GetRevision()))
	require.NoError(t, err)
	require.Len(t, resp.Kvs, 1)
	assert.Equal(t, "v1", string(resp.Kvs[0].GetValue()))
}

func TestIntegration_HistoryRetention_ConcurrentPuts(t *testing.T) {
	t.Parallel()

	const (
		retain  = 3
		writers = 4
		perKey  = 50
	)

	s := newRetentionSuite(t, retain)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	var wg sync.WaitGroup

	errs := make(chan error, writers*perKey)

	for w := range writers {
		wg.Go(func() {
			key := fmt.Sprintf("/prod/hr-concurrent-%d.json", w)

			for i := 1; i <= perKey; i++ {
				if _, err := cli.Put(ctx, key, fmt.Sprintf("v%d", i)); err != nil {
					errs <- fmt.Errorf("%s v%d: %w", key, i, err)
				}
			}
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err, "every put succeeds while the pruner runs")
	}

	resp, err := cli.Get(ctx, "/prod/hr-concurrent-", clientv3.WithPrefix())
	require.NoError(t, err)
	require.Len(t, resp.Kvs, writers)

	for _, kv := range resp.Kvs {
		assert.Equal(t, fmt.Sprintf("v%d", perKey), string(kv.GetValue()), string(kv.GetKey()))
		assert.Equal(t, int64(perKey), kv.GetVersion(), string(kv.GetKey()))
	}

	awaitCompacted(t, s, resp.Header.GetRevision()-retain)
}

// newRetentionSuite starts a suite keeping the newest retain revisions, with
// the history pruner running.
func newRetentionSuite(t *testing.T, retain int64) *itest.Suite {
	t.Helper()

	s := itest.NewWithHistoryRetention(t, retain)
	s.StartHistoryPruner(t)

	return s
}

// awaitCompacted waits until the pruner has compacted the store to want.
func awaitCompacted(t *testing.T, s *itest.Suite, want int64) {
	t.Helper()

	var got int64

	require.Eventually(t, func() bool {
		bounds, err := s.Adapters.ConfigRepo.RevisionBounds(t.Context())
		if err != nil {
			return false
		}

		got = bounds.Compacted

		return got == want
	}, 10*time.Second, 10*time.Millisecond, "compacted revision never reached %d", want)

	assert.Equal(t, want, got)
}
