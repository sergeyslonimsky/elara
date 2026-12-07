//go:build integration

// Watch with prev_kv, through clientv3 against the real etcd-compatible gRPC
// server, both live and replayed from a past revision (WithRev): each event
// carries the key as it was before the change, exactly as etcd reports it, and
// none when the change created the key.
package etcdv3_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// prevKVWire is everything an event's PrevKv carries on the wire.
type prevKVWire struct {
	Key            string
	Value          string
	CreateRevision int64
	ModRevision    int64
	Version        int64
	Lease          int64
}

// prevKVEvent is an event's type, key, revision and PrevKv (nil when absent).
type prevKVEvent struct {
	Type        mvccpb.Event_EventType
	Key         string
	ModRevision int64
	PrevKv      *prevKVWire
}

type prevKVResponse struct {
	Revision int64
	Events   []prevKVEvent
}

func TestIntegration_WatchPrevKV(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// run writes the setup state, calls start with the revision the watch
		// starts from, then writes the changes the watch must report and
		// returns the responses it must receive.
		run func(t *testing.T, cli *clientv3.Client, prefix string, start func(from int64)) []prevKVResponse
	}{
		{
			name: "put over an existing key carries the previous pair",
			run: func(t *testing.T, cli *clientv3.Client, prefix string, start func(int64)) []prevKVResponse {
				t.Helper()
				ctx := t.Context()

				key := prefix + "k"

				grant, err := cli.Grant(ctx, 60)
				require.NoError(t, err)

				p1, err := cli.Put(ctx, key, "v1", clientv3.WithLease(grant.ID))
				require.NoError(t, err)

				r1 := p1.Header.GetRevision()
				start(r1 + 1)

				p2, err := cli.Put(ctx, key, "v2")
				require.NoError(t, err)

				return []prevKVResponse{{Revision: p2.Header.GetRevision(), Events: []prevKVEvent{{
					Type: mvccpb.PUT, Key: key, ModRevision: p2.Header.GetRevision(),
					PrevKv: &prevKVWire{
						Key: key, Value: "v1", CreateRevision: r1, ModRevision: r1, Version: 1,
						Lease: int64(grant.ID),
					},
				}}}}
			},
		},
		{
			name: "create carries none",
			run: func(t *testing.T, cli *clientv3.Client, prefix string, start func(int64)) []prevKVResponse {
				t.Helper()
				ctx := t.Context()

				key := prefix + "k"

				before, err := cli.Get(ctx, key)
				require.NoError(t, err)
				start(before.Header.GetRevision() + 1)

				p1, err := cli.Put(ctx, key, "v1")
				require.NoError(t, err)

				r1 := p1.Header.GetRevision()

				return []prevKVResponse{{Revision: r1, Events: []prevKVEvent{
					{Type: mvccpb.PUT, Key: key, ModRevision: r1},
				}}}
			},
		},
		{
			name: "delete carries the deleted pair with its lease",
			run: func(t *testing.T, cli *clientv3.Client, prefix string, start func(int64)) []prevKVResponse {
				t.Helper()
				ctx := t.Context()

				key := prefix + "k"

				grant, err := cli.Grant(ctx, 60)
				require.NoError(t, err)

				p1, err := cli.Put(ctx, key, "v1")
				require.NoError(t, err)
				p2, err := cli.Put(ctx, key, "v2", clientv3.WithLease(grant.ID))
				require.NoError(t, err)

				r1, r2 := p1.Header.GetRevision(), p2.Header.GetRevision()
				start(r2 + 1)

				d, err := cli.Delete(ctx, key)
				require.NoError(t, err)

				rd := d.Header.GetRevision()

				return []prevKVResponse{{Revision: rd, Events: []prevKVEvent{{
					Type: mvccpb.DELETE, Key: key, ModRevision: rd,
					PrevKv: &prevKVWire{
						Key: key, Value: "v2", CreateRevision: r1, ModRevision: r2, Version: 2,
						Lease: int64(grant.ID),
					},
				}}}}
			},
		},
		{
			name: "recreate after a delete carries none",
			run: func(t *testing.T, cli *clientv3.Client, prefix string, start func(int64)) []prevKVResponse {
				t.Helper()
				ctx := t.Context()

				key := prefix + "k"

				_, err := cli.Put(ctx, key, "v1")
				require.NoError(t, err)
				d, err := cli.Delete(ctx, key)
				require.NoError(t, err)

				start(d.Header.GetRevision() + 1)

				p3, err := cli.Put(ctx, key, "v3")
				require.NoError(t, err)

				r3 := p3.Header.GetRevision()

				return []prevKVResponse{{Revision: r3, Events: []prevKVEvent{
					{Type: mvccpb.PUT, Key: key, ModRevision: r3},
				}}}
			},
		},
		{
			name: "txn over two existing keys is one response, each event with its own pair",
			run: func(t *testing.T, cli *clientv3.Client, prefix string, start func(int64)) []prevKVResponse {
				t.Helper()
				ctx := t.Context()

				a, b := prefix+"a", prefix+"b"

				pa, err := cli.Put(ctx, a, "a1")
				require.NoError(t, err)
				pb, err := cli.Put(ctx, b, "b1")
				require.NoError(t, err)

				ra, rb := pa.Header.GetRevision(), pb.Header.GetRevision()
				start(rb + 1)

				txn, err := cli.Txn(ctx).Then(
					clientv3.OpPut(b, "b2"),
					clientv3.OpPut(a, "a2"),
				).Commit()
				require.NoError(t, err)

				r := txn.Header.GetRevision()

				return []prevKVResponse{{Revision: r, Events: []prevKVEvent{
					{
						Type: mvccpb.PUT, Key: b, ModRevision: r,
						PrevKv: &prevKVWire{Key: b, Value: "b1", CreateRevision: rb, ModRevision: rb, Version: 1},
					},
					{
						Type: mvccpb.PUT, Key: a, ModRevision: r,
						PrevKv: &prevKVWire{Key: a, Value: "a1", CreateRevision: ra, ModRevision: ra, Version: 1},
					},
				}}}
			},
		},
		{
			// etcd rejects a txn putting one key twice (gapTxnDuplicateKey);
			// Elara accepts it. Both events then share a revision, so both carry
			// the key as it was before that revision, not what the first put left.
			name: "txn putting one key twice carries the state before the txn on both events",
			run: func(t *testing.T, cli *clientv3.Client, prefix string, start func(int64)) []prevKVResponse {
				t.Helper()
				ctx := t.Context()

				a := prefix + "a"

				p0, err := cli.Put(ctx, a, "v0")
				require.NoError(t, err)

				r0 := p0.Header.GetRevision()
				start(r0 + 1)

				txn, err := cli.Txn(ctx).Then(
					clientv3.OpPut(a, "v1"),
					clientv3.OpPut(a, "v2"),
				).Commit()
				require.NoError(t, err)

				r := txn.Header.GetRevision()
				before := &prevKVWire{Key: a, Value: "v0", CreateRevision: r0, ModRevision: r0, Version: 1}

				return []prevKVResponse{{Revision: r, Events: []prevKVEvent{
					{Type: mvccpb.PUT, Key: a, ModRevision: r, PrevKv: before},
					{Type: mvccpb.PUT, Key: a, ModRevision: r, PrevKv: before},
				}}}
			},
		},
	}

	for _, tt := range tests {
		for _, mode := range []string{"live", "replay"} {
			t.Run(tt.name+"/"+mode, func(t *testing.T) {
				t.Parallel()

				s := itest.New(t)
				cli := s.StartEtcd(t)

				const prefix = "/prod/wpk/"

				var (
					ch   clientv3.WatchChan
					from int64
				)

				want := tt.run(t, cli, prefix, func(rev int64) {
					from = rev

					if mode == "live" {
						ch = cli.Watch(t.Context(), prefix, clientv3.WithPrefix(), clientv3.WithPrevKV(),
							clientv3.WithCreatedNotify())
						awaitCreated(t, ch)
					}
				})

				if mode == "replay" {
					ch = cli.Watch(t.Context(), prefix, clientv3.WithPrefix(), clientv3.WithPrevKV(),
						clientv3.WithRev(from))
				}

				assert.Equal(t, want, readPrevKVResponses(t, ch, len(want)))
			})
		}
	}
}

func TestIntegration_WatchPrevKV_NotAskedFor(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/wpk-none.json"

	p1, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)

	live := cli.Watch(ctx, key, clientv3.WithCreatedNotify())
	awaitCreated(t, live)

	p2, err := cli.Put(ctx, key, "v2")
	require.NoError(t, err)
	d, err := cli.Delete(ctx, key)
	require.NoError(t, err)

	r2, rd := p2.Header.GetRevision(), d.Header.GetRevision()

	want := []prevKVResponse{
		{Revision: r2, Events: []prevKVEvent{{Type: mvccpb.PUT, Key: key, ModRevision: r2}}},
		{Revision: rd, Events: []prevKVEvent{{Type: mvccpb.DELETE, Key: key, ModRevision: rd}}},
	}

	assert.Equal(t, want, readPrevKVResponses(t, live, 2), "live")

	replay := cli.Watch(ctx, key, clientv3.WithRev(p1.Header.GetRevision()+1))
	assert.Equal(t, want, readPrevKVResponses(t, replay, 2), "replay")
}

// readPrevKVResponses reads n event responses from ch.
func readPrevKVResponses(t *testing.T, ch clientv3.WatchChan, n int) []prevKVResponse {
	t.Helper()

	got := make([]prevKVResponse, 0, n)
	timeout := time.After(10 * time.Second)

	for len(got) < n {
		select {
		case resp, ok := <-ch:
			require.True(t, ok, "watch channel closed after %d of %d responses", len(got), n)
			require.NoError(t, resp.Err())

			r := prevKVResponse{Revision: resp.Header.GetRevision()}
			for _, ev := range resp.Events {
				e := prevKVEvent{
					Type:        ev.GetType(),
					Key:         string(ev.GetKv().GetKey()),
					ModRevision: ev.GetKv().GetModRevision(),
				}

				if p := ev.GetPrevKv(); p != nil {
					e.PrevKv = &prevKVWire{
						Key:            string(p.GetKey()),
						Value:          string(p.GetValue()),
						CreateRevision: p.GetCreateRevision(),
						ModRevision:    p.GetModRevision(),
						Version:        p.GetVersion(),
						Lease:          p.GetLease(),
					}
				}

				r.Events = append(r.Events, e)
			}

			got = append(got, r)
		case <-timeout:
			t.Fatalf("timed out after %d of %d responses: %+v", len(got), n, got)
		}
	}

	return got
}
