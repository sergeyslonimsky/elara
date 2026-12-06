//go:build integration

// Round-trip conformance of WatchCreateRequest.filters (NOPUT, NODELETE)
// through clientv3 against the real etcd-compatible gRPC server, for a live
// watch and for a StartRevision replay alike.
package etcdv3_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// filterOp is one write in a filter scenario: a put or a delete of key
// (relative to the case's namespace prefix).
type filterOp struct {
	delete bool
	key    string
}

// wireEvent is the part of a received watch event the filter tests compare.
type wireEvent struct {
	Type     mvccpb.Event_EventType
	Key      string
	Revision int64
}

func TestIntegration_WatchConformance_Filters(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)

	// Both op lists interleave puts and deletes on two keys and end with the
	// type the filter keeps, so a leaked event always arrives before the last
	// expected one: reading exactly the expected count is enough to catch it.
	tests := []struct {
		name     string
		ns       string
		filter   clientv3.OpOption
		ops      []filterOp
		wantType mvccpb.Event_EventType
	}{
		{
			name:   "NOPUT keeps only deletes",
			ns:     "watchfilter-noput",
			filter: clientv3.WithFilterPut(),
			ops: []filterOp{
				{key: "a"},
				{key: "b"},
				{delete: true, key: "a"},
				{key: "a"},
				{delete: true, key: "b"},
				{key: "b"},
				{delete: true, key: "a"},
			},
			wantType: mvccpb.DELETE,
		},
		{
			name:   "NODELETE keeps only puts",
			ns:     "watchfilter-nodelete",
			filter: clientv3.WithFilterDelete(),
			ops: []filterOp{
				{key: "a"},
				{key: "b"},
				{delete: true, key: "a"},
				{key: "a"},
				{delete: true, key: "b"},
				{delete: true, key: "a"},
				{key: "b"},
			},
			wantType: mvccpb.PUT,
		},
	}

	modes := []struct {
		name   string
		replay bool
	}{
		{name: "live", replay: false},
		{name: "replay", replay: true},
	}

	for _, tt := range tests {
		for _, mode := range modes {
			t.Run(tt.name+"/"+mode.name, func(t *testing.T) {
				t.Parallel()

				ctx := t.Context()
				// Distinct namespace per case so parallel cases never see
				// each other's events.
				prefix := "/" + tt.ns + "-" + mode.name + "/"

				var watchCh clientv3.WatchChan

				if !mode.replay {
					watchCh = cli.Watch(ctx, prefix, clientv3.WithPrefix(), tt.filter, clientv3.WithCreatedNotify())
					awaitCreated(t, watchCh)
				}

				want, firstRev := applyFilterOps(ctx, t, cli, prefix, tt.ops, tt.wantType)

				if mode.replay {
					watchCh = cli.Watch(ctx, prefix, clientv3.WithPrefix(), tt.filter, clientv3.WithRev(firstRev))
				}

				got := readWireEvents(t, watchCh, len(want))
				assert.Equal(t, want, got)
			})
		}
	}
}

// applyFilterOps runs ops under prefix and returns the events a watch with
// the filter should deliver (those of type keep) plus the first write's
// revision, which is where a replay watch has to start.
func applyFilterOps(
	ctx context.Context,
	t *testing.T,
	cli *clientv3.Client,
	prefix string,
	ops []filterOp,
	keep mvccpb.Event_EventType,
) ([]wireEvent, int64) {
	t.Helper()

	var (
		want     []wireEvent
		firstRev int64
	)

	for _, op := range ops {
		key := prefix + op.key

		var (
			rev int64
			typ mvccpb.Event_EventType
		)

		if op.delete {
			resp, err := cli.Delete(ctx, key)
			require.NoError(t, err)
			require.Equal(t, int64(1), resp.Deleted, "delete of %s must remove the key", key)

			rev, typ = resp.Header.GetRevision(), mvccpb.DELETE
		} else {
			resp, err := cli.Put(ctx, key, "v")
			require.NoError(t, err)

			rev, typ = resp.Header.GetRevision(), mvccpb.PUT
		}

		if firstRev == 0 {
			firstRev = rev
		}

		if typ == keep {
			want = append(want, wireEvent{Type: typ, Key: key, Revision: rev})
		}
	}

	return want, firstRev
}

// awaitCreated blocks until the watch's Created notification arrives, so
// writes issued afterwards are guaranteed to be seen by the live watcher.
func awaitCreated(t *testing.T, ch clientv3.WatchChan) {
	t.Helper()

	select {
	case resp, ok := <-ch:
		require.True(t, ok, "watch channel closed before Created")
		require.NoError(t, resp.Err())
		require.True(t, resp.Created, "first watch response must be Created")
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the watch to be created")
	}
}

// readWireEvents reads events from ch until at least n have arrived and
// returns all of them; a response carrying more than expected surfaces as a
// longer slice.
func readWireEvents(t *testing.T, ch clientv3.WatchChan, n int) []wireEvent {
	t.Helper()

	got := make([]wireEvent, 0, n)
	timeout := time.After(10 * time.Second)

	for len(got) < n {
		select {
		case resp, ok := <-ch:
			require.True(t, ok, "watch channel closed after %d of %d events", len(got), n)
			require.NoError(t, resp.Err())

			for _, ev := range resp.Events {
				got = append(got, wireEvent{
					Type:     ev.GetType(),
					Key:      string(ev.GetKv().GetKey()),
					Revision: ev.GetKv().GetModRevision(),
				})
			}
		case <-timeout:
			t.Fatalf("timed out after %d of %d events: %+v", len(got), n, got)
		}
	}

	return got
}
