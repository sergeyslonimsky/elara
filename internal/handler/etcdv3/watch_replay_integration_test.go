//go:build integration

// Watch replay from a past revision (WithRev), through clientv3 against the
// real etcd-compatible gRPC server: one response per revision carrying every
// change of a transaction, KeyValues exactly as etcd reports them, and a start
// below the compacted revision cancelled with etcd's compacted error.
package etcdv3_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// replayEvent is everything a replayed event carries on the wire.
type replayEvent struct {
	Type           mvccpb.Event_EventType
	Key            string
	Value          string
	CreateRevision int64
	ModRevision    int64
	Version        int64
	Lease          int64
}

// replayResponse is one replayed WatchResponse: its header revision and events.
type replayResponse struct {
	Revision int64
	Events   []replayEvent
}

func TestIntegration_WatchReplay(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// run performs the writes under prefix on cli and returns the revision
		// to watch from and the responses the watch must replay.
		run func(t *testing.T, cli *clientv3.Client, prefix string) (int64, []replayResponse)
	}{
		{
			name: "txn with three puts is one response in op order",
			run: func(t *testing.T, cli *clientv3.Client, prefix string) (int64, []replayResponse) {
				t.Helper()
				ctx := t.Context()

				p0, err := cli.Put(ctx, prefix+"a", "a0")
				require.NoError(t, err)

				r0 := p0.Header.GetRevision()

				txn, err := cli.Txn(ctx).Then(
					clientv3.OpPut(prefix+"c", "c1"),
					clientv3.OpPut(prefix+"a", "a1"),
					clientv3.OpPut(prefix+"b", "b1"),
				).Commit()
				require.NoError(t, err)

				r := txn.Header.GetRevision()

				return r, []replayResponse{{
					Revision: r,
					Events: []replayEvent{
						{
							Type: mvccpb.PUT, Key: prefix + "c", Value: "c1",
							CreateRevision: r, ModRevision: r, Version: 1,
						},
						{
							Type: mvccpb.PUT, Key: prefix + "a", Value: "a1",
							CreateRevision: r0, ModRevision: r, Version: 2,
						},
						{
							Type: mvccpb.PUT, Key: prefix + "b", Value: "b1",
							CreateRevision: r, ModRevision: r, Version: 1,
						},
					},
				}}
			},
		},
		{
			name: "multi-key DeleteRange is one response of DELETE events",
			run: func(t *testing.T, cli *clientv3.Client, prefix string) (int64, []replayResponse) {
				t.Helper()
				ctx := t.Context()

				txn, err := cli.Txn(ctx).Then(
					clientv3.OpPut(prefix+"a", "a1"),
					clientv3.OpPut(prefix+"b", "b1"),
				).Commit()
				require.NoError(t, err)

				r1 := txn.Header.GetRevision()

				del, err := cli.Delete(ctx, prefix, clientv3.WithPrefix())
				require.NoError(t, err)
				require.Equal(t, int64(2), del.Deleted)

				r2 := del.Header.GetRevision()

				return r1, []replayResponse{
					{
						Revision: r1,
						Events: []replayEvent{
							{
								Type: mvccpb.PUT, Key: prefix + "a", Value: "a1",
								CreateRevision: r1, ModRevision: r1, Version: 1,
							},
							{
								Type: mvccpb.PUT, Key: prefix + "b", Value: "b1",
								CreateRevision: r1, ModRevision: r1, Version: 1,
							},
						},
					},
					{
						Revision: r2,
						Events: []replayEvent{
							{Type: mvccpb.DELETE, Key: prefix + "a", ModRevision: r2},
							{Type: mvccpb.DELETE, Key: prefix + "b", ModRevision: r2},
						},
					},
				}
			},
		},
		{
			name: "put, delete, put starts a new generation",
			run: func(t *testing.T, cli *clientv3.Client, prefix string) (int64, []replayResponse) {
				t.Helper()
				ctx := t.Context()

				key := prefix + "k"

				p1, err := cli.Put(ctx, key, "v1")
				require.NoError(t, err)
				p2, err := cli.Put(ctx, key, "v2")
				require.NoError(t, err)
				d, err := cli.Delete(ctx, key)
				require.NoError(t, err)
				p4, err := cli.Put(ctx, key, "v4")
				require.NoError(t, err)

				r1, r2, r3, r4 := p1.Header.GetRevision(), p2.Header.GetRevision(),
					d.Header.GetRevision(), p4.Header.GetRevision()

				return r1, []replayResponse{
					{Revision: r1, Events: []replayEvent{{
						Type: mvccpb.PUT, Key: key, Value: "v1",
						CreateRevision: r1, ModRevision: r1, Version: 1,
					}}},
					{Revision: r2, Events: []replayEvent{{
						Type: mvccpb.PUT, Key: key, Value: "v2",
						CreateRevision: r1, ModRevision: r2, Version: 2,
					}}},
					{Revision: r3, Events: []replayEvent{{Type: mvccpb.DELETE, Key: key, ModRevision: r3}}},
					{Revision: r4, Events: []replayEvent{{
						Type: mvccpb.PUT, Key: key, Value: "v4",
						CreateRevision: r4, ModRevision: r4, Version: 1,
					}}},
				}
			},
		},
		{
			name: "put with a lease replays the lease",
			run: func(t *testing.T, cli *clientv3.Client, prefix string) (int64, []replayResponse) {
				t.Helper()
				ctx := t.Context()

				key := prefix + "leased"

				grant, err := cli.Grant(ctx, 60)
				require.NoError(t, err)

				p1, err := cli.Put(ctx, key, "v1", clientv3.WithLease(grant.ID))
				require.NoError(t, err)
				p2, err := cli.Put(ctx, key, "v2")
				require.NoError(t, err)

				r1, r2 := p1.Header.GetRevision(), p2.Header.GetRevision()

				return r1, []replayResponse{
					{Revision: r1, Events: []replayEvent{{
						Type: mvccpb.PUT, Key: key, Value: "v1",
						CreateRevision: r1, ModRevision: r1, Version: 1, Lease: int64(grant.ID),
					}}},
					{Revision: r2, Events: []replayEvent{{
						Type: mvccpb.PUT, Key: key, Value: "v2",
						CreateRevision: r1, ModRevision: r2, Version: 2,
					}}},
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			cli := s.StartEtcd(t)

			const prefix = "/prod/wr/"

			from, want := tt.run(t, cli, prefix)

			ch := cli.Watch(t.Context(), prefix, clientv3.WithPrefix(), clientv3.WithRev(from))

			assert.Equal(t, want, readReplayResponses(t, ch, len(want)))
		})
	}
}

func TestIntegration_WatchReplay_Compacted(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/wr-compacted.json"

	p1, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)
	_, err = cli.Put(ctx, key, "v2")
	require.NoError(t, err)

	compact := compactAtCurrent(t, s, cli)

	p3, err := cli.Put(ctx, key, "v3")
	require.NoError(t, err)

	r1, r3 := p1.Header.GetRevision(), p3.Header.GetRevision()

	// A live watch on the same client, hence the same gRPC watch stream.
	live := cli.Watch(ctx, key, clientv3.WithCreatedNotify())
	awaitCreated(t, live)

	compacted := cli.Watch(ctx, key, clientv3.WithRev(compact-1))

	select {
	case resp, ok := <-compacted:
		require.True(t, ok, "the compacted watch must report why it ends")
		assert.True(t, resp.Canceled, "a start below the compacted revision cancels the watch")
		assert.Equal(t, compact, resp.CompactRevision)
		require.ErrorIs(t, resp.Err(), rpctypes.ErrCompacted)
		assert.Empty(t, resp.Events, "nothing from the compacted history is replayed")
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the compacted watch to be cancelled")
	}

	select {
	case resp, ok := <-compacted:
		require.False(t, ok, "the cancelled watch's channel closes, got %+v", resp)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the compacted watch's channel to close")
	}

	p4, err := cli.Put(ctx, key, "v4")
	require.NoError(t, err)

	r4 := p4.Header.GetRevision()

	assert.Equal(t, []replayResponse{{Revision: r4, Events: []replayEvent{{
		Type: mvccpb.PUT, Key: key, Value: "v4",
		CreateRevision: r1, ModRevision: r4, Version: 4,
	}}}}, readReplayResponses(t, live, 1), "the stream's other watch stays live")

	atCompacted := cli.Watch(ctx, key, clientv3.WithRev(compact))

	assert.Equal(t, []replayResponse{
		{Revision: compact, Events: []replayEvent{{
			Type: mvccpb.PUT, Key: key, Value: "v2",
			CreateRevision: r1, ModRevision: compact, Version: 2,
		}}},
		{Revision: r3, Events: []replayEvent{{
			Type: mvccpb.PUT, Key: key, Value: "v3",
			CreateRevision: r1, ModRevision: r3, Version: 3,
		}}},
		{Revision: r4, Events: []replayEvent{{
			Type: mvccpb.PUT, Key: key, Value: "v4",
			CreateRevision: r1, ModRevision: r4, Version: 4,
		}}},
	}, readReplayResponses(t, atCompacted, 3), "a start at the compacted revision replays from it")
}

// readReplayResponses reads n event responses from ch.
func readReplayResponses(t *testing.T, ch clientv3.WatchChan, n int) []replayResponse {
	t.Helper()

	got := make([]replayResponse, 0, n)
	timeout := time.After(10 * time.Second)

	for len(got) < n {
		select {
		case resp, ok := <-ch:
			require.True(t, ok, "watch channel closed after %d of %d responses", len(got), n)
			require.NoError(t, resp.Err())

			r := replayResponse{Revision: resp.Header.GetRevision()}
			for _, ev := range resp.Events {
				kv := ev.GetKv()
				r.Events = append(r.Events, replayEvent{
					Type:           ev.GetType(),
					Key:            string(kv.GetKey()),
					Value:          string(kv.GetValue()),
					CreateRevision: kv.GetCreateRevision(),
					ModRevision:    kv.GetModRevision(),
					Version:        kv.GetVersion(),
					Lease:          kv.GetLease(),
				})
			}

			got = append(got, r)
		case <-timeout:
			t.Fatalf("timed out after %d of %d responses: %+v", len(got), n, got)
		}
	}

	return got
}
