package etcdv3_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// replayedResponse is the part of a replayed WatchResponse these tests pin.
type replayedResponse struct {
	Revision int64
	WatchID  int64
	Events   []*mvccpb.Event
}

func TestWatchServer_Replay(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		rev       int64
		compacted int64
		records   []*domain.RevisionRecord
		startRev  int64
		want      []replayedResponse
	}{
		{
			name: "one revision with three puts is one response in sub order",
			rev:  4,
			records: []*domain.RevisionRecord{
				putRecord("default", "/c", 3, 0, "vc", 1, 3),
				putRecord("default", "/a", 3, 1, "va", 2, 2),
				leasedPutRecord("default", "/b", 3, 2, "vb", 0x42),
				deleteRecord("default", "/a", 4, 0),
			},
			startRev: 3,
			want: []replayedResponse{
				{
					Revision: 3,
					WatchID:  1,
					Events: []*mvccpb.Event{
						{Type: mvccpb.PUT, Kv: &mvccpb.KeyValue{
							Key: []byte("/default/c"), Value: []byte("vc"),
							CreateRevision: 3, ModRevision: 3, Version: 1,
						}},
						{Type: mvccpb.PUT, Kv: &mvccpb.KeyValue{
							Key: []byte("/default/a"), Value: []byte("va"),
							CreateRevision: 2, ModRevision: 3, Version: 2,
						}},
						{Type: mvccpb.PUT, Kv: &mvccpb.KeyValue{
							Key: []byte("/default/b"), Value: []byte("vb"),
							CreateRevision: 3, ModRevision: 3, Version: 1, Lease: 0x42,
						}},
					},
				},
				{
					Revision: 4,
					WatchID:  1,
					Events: []*mvccpb.Event{
						{Type: mvccpb.DELETE, Kv: &mvccpb.KeyValue{Key: []byte("/default/a"), ModRevision: 4}},
					},
				},
			},
		},
		{
			name:      "start equal to the compacted revision replays it",
			rev:       5,
			compacted: 3,
			records: []*domain.RevisionRecord{
				putRecord("default", "/a", 3, 0, "v1", 1, 3),
				putRecord("default", "/a", 5, 0, "v2", 2, 3),
			},
			startRev: 3,
			want: []replayedResponse{
				{
					Revision: 3,
					WatchID:  1,
					Events: []*mvccpb.Event{
						{Type: mvccpb.PUT, Kv: &mvccpb.KeyValue{
							Key: []byte("/default/a"), Value: []byte("v1"),
							CreateRevision: 3, ModRevision: 3, Version: 1,
						}},
					},
				},
				{
					Revision: 5,
					WatchID:  1,
					Events: []*mvccpb.Event{
						{Type: mvccpb.PUT, Kv: &mvccpb.KeyValue{
							Key: []byte("/default/a"), Value: []byte("v2"),
							CreateRevision: 3, ModRevision: 5, Version: 2,
						}},
					},
				},
			},
		},
		{
			name: "records before the start revision are not replayed",
			rev:  6,
			records: []*domain.RevisionRecord{
				putRecord("default", "/a", 2, 0, "old", 1, 2),
				deleteRecord("default", "/a", 4, 0),
				putRecord("default", "/a", 6, 0, "new", 1, 6),
			},
			startRev: 5,
			want: []replayedResponse{
				{
					Revision: 6,
					WatchID:  1,
					Events: []*mvccpb.Event{
						{Type: mvccpb.PUT, Kv: &mvccpb.KeyValue{
							Key: []byte("/default/a"), Value: []byte("new"),
							CreateRevision: 6, ModRevision: 6, Version: 1,
						}},
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{rev: tt.rev, compacted: tt.compacted, records: tt.records}
			ws := etcdv3.NewWatchServer(repo, &fakeWatchPublisher{}, testAuthz())

			stream, done, cancel := startNamespaceWatch(t, ws, tt.startRev)

			waitForResps(t, stream, 1+len(tt.want))
			time.Sleep(20 * time.Millisecond)
			resps := stream.snapshotResps()

			require.Len(t, resps, 1+len(tt.want), "Created + one response per replayed revision")
			assert.True(t, resps[0].GetCreated(), "first response must be the Created ack")
			assert.Equal(t, tt.want, replayed(resps[1:]))

			cancel()
			awaitWatchExit(t, done)
		})
	}
}

// TestWatchServer_Replay_PagesKeepRevisionsWhole replays more records than one
// page holds, with a multi-change revision across the page limit: it must
// arrive as one response, and replay must continue on the next page.
func TestWatchServer_Replay_PagesKeepRevisionsWhole(t *testing.T) {
	t.Parallel()

	const singles = 255 // one record per revision 2..256

	records := make([]*domain.RevisionRecord, 0, singles+4)
	for rev := int64(2); rev < 2+singles; rev++ {
		records = append(records, putRecord("default", "/k", rev, 0, "v", rev-1, 2))
	}

	straddling := int64(2 + singles)
	records = append(records,
		putRecord("default", "/x", straddling, 0, "x", 1, straddling),
		putRecord("default", "/y", straddling, 1, "y", 1, straddling),
		putRecord("default", "/z", straddling, 2, "z", 1, straddling),
		deleteRecord("default", "/k", straddling+1, 0),
	)

	repo := &fakeWatchRepo{rev: straddling + 1, records: records}
	ws := etcdv3.NewWatchServer(repo, &fakeWatchPublisher{}, testAuthz())

	stream, done, cancel := startNamespaceWatch(t, ws, 1)

	wantResps := 1 + singles + 2
	waitForResps(t, stream, wantResps)
	time.Sleep(20 * time.Millisecond)
	resps := stream.snapshotResps()

	require.Len(t, resps, wantResps, "Created + one response per revision")

	for i, r := range resps[1 : 1+singles] {
		assert.Equal(t, int64(i+2), r.GetHeader().GetRevision())
	}

	whole := resps[1+singles]
	assert.Equal(t, straddling, whole.GetHeader().GetRevision())
	assert.Equal(t, []deliveredEvent{
		{Type: mvccpb.PUT, Key: "/default/x"},
		{Type: mvccpb.PUT, Key: "/default/y"},
		{Type: mvccpb.PUT, Key: "/default/z"},
	}, watchedEvents(whole), "the revision across the page limit stays one response")

	last := resps[len(resps)-1]
	assert.Equal(t, straddling+1, last.GetHeader().GetRevision())
	assert.Equal(t, []deliveredEvent{{Type: mvccpb.DELETE, Key: "/default/k"}}, watchedEvents(last))

	cancel()
	awaitWatchExit(t, done)
}

// TestWatchServer_Replay_BelowCompacted checks that a watch starting below the
// compacted revision is cancelled the way etcd cancels it, and that the
// stream's other watches keep working.
func TestWatchServer_Replay_BelowCompacted(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{
		rev:       10,
		compacted: 5,
		records: []*domain.RevisionRecord{
			putRecord("default", "/a", 5, 0, "v5", 1, 5),
			putRecord("default", "/a", 7, 0, "v7", 2, 5),
		},
	}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	stream, done, cancel := startNamespaceWatch(t, ws, 4)

	resps := waitForResps(t, stream, 2)
	assert.True(t, resps[0].GetCreated(), "first response must be the Created ack")

	canceled := resps[1]
	assert.Equal(t, int64(1), canceled.GetWatchId())
	assert.True(t, canceled.GetCanceled(), "the compacted watch is cancelled")
	assert.Equal(t, int64(5), canceled.GetCompactRevision())
	assert.Empty(t, canceled.GetCancelReason(), "etcd sends no cancel reason for a compacted start")
	assert.Equal(t, int64(0), canceled.GetHeader().GetRevision(), "etcd stamps header revision 0")
	assert.Empty(t, canceled.GetEvents(), "nothing from the compacted history is replayed")

	// The cancelled watch releases its subscription.
	waitForSubscriptions(t, pub, 0)

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/default/"),
				RangeEnd: []byte("/default0"),
			},
		},
	})

	resps = waitForResps(t, stream, 3)
	assert.True(t, resps[2].GetCreated())
	assert.Equal(t, int64(2), resps[2].GetWatchId())

	waitForSubscriptions(t, pub, 1)
	pub.push(putWatchEvent("default", "/b", 11))

	resps = waitForResps(t, stream, 4)
	require.Len(t, resps, 4)
	assert.Equal(t, int64(2), resps[3].GetWatchId(), "the second watch stays live")
	assert.Equal(t, int64(11), resps[3].GetHeader().GetRevision())
	assert.Equal(t, []deliveredEvent{{Type: mvccpb.PUT, Key: "/default/b"}}, watchedEvents(resps[3]))

	cancel()
	awaitWatchExit(t, done)
}

// TestWatchServer_Replay_DropsLiveRevisionsAlreadyReplayed checks the dedup
// between replay and the live subscription: a live revision at or below the
// last replayed main revision is dropped as a whole.
func TestWatchServer_Replay_DropsLiveRevisionsAlreadyReplayed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		live [][]domain.WatchEvent
		want []int64 // header revisions of the live responses delivered
	}{
		{
			name: "live revision below the last replayed one is dropped",
			live: [][]domain.WatchEvent{
				{putWatchEvent("default", "/a", 4)},
				{putWatchEvent("default", "/a", 6)},
			},
			want: []int64{6},
		},
		{
			name: "live revision equal to the last replayed one is dropped whole",
			live: [][]domain.WatchEvent{
				{putWatchEvent("default", "/a", 5), deleteWatchEvent("default", "/b", 5)},
				{deleteWatchEvent("default", "/a", 7)},
			},
			want: []int64{7},
		},
		{
			name: "every newer live revision is delivered",
			live: [][]domain.WatchEvent{
				{putWatchEvent("default", "/a", 6)},
				{putWatchEvent("default", "/a", 8)},
			},
			want: []int64{6, 8},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{
				rev: 5,
				records: []*domain.RevisionRecord{
					putRecord("default", "/a", 3, 0, "v3", 1, 3),
					putRecord("default", "/a", 5, 0, "v5", 2, 3),
					deleteRecord("default", "/b", 5, 1),
				},
			}
			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

			stream, done, cancel := startNamespaceWatch(t, ws, 1)

			// Created + replayed revisions 3 and 5.
			waitForResps(t, stream, 3)
			waitForSubscriptions(t, pub, 1)

			for _, batch := range tt.live {
				pub.pushBatch(batch...)
			}

			waitForResps(t, stream, 3+len(tt.want))
			time.Sleep(20 * time.Millisecond)
			resps := stream.snapshotResps()
			require.Len(t, resps, 3+len(tt.want))

			assert.Equal(t, int64(3), resps[1].GetHeader().GetRevision())
			assert.Equal(t, int64(5), resps[2].GetHeader().GetRevision())

			got := make([]int64, 0, len(tt.want))
			for _, r := range resps[3:] {
				got = append(got, r.GetHeader().GetRevision())
			}
			assert.Equal(t, tt.want, got)

			cancel()
			awaitWatchExit(t, done)
		})
	}
}

func replayed(resps []*etcdserverpb.WatchResponse) []replayedResponse {
	out := make([]replayedResponse, 0, len(resps))
	for _, r := range resps {
		out = append(out, replayedResponse{
			Revision: r.GetHeader().GetRevision(),
			WatchID:  r.GetWatchId(),
			Events:   r.GetEvents(),
		})
	}

	return out
}

// putRecord is the record of a put of value to ns/path at (main, sub).
func putRecord(ns, path string, main, sub int64, value string, version, createRev int64) *domain.RevisionRecord {
	return &domain.RevisionRecord{
		Key:       domain.KeyRef{Namespace: ns, Path: path},
		Rev:       domain.Revision{Main: main, Sub: sub},
		Value:     []byte(value),
		Version:   version,
		CreateRev: createRev,
	}
}

// leasedPutRecord is the record of a put creating ns/path at (main, sub)
// under lease.
func leasedPutRecord(ns, path string, main, sub int64, value string, lease int64) *domain.RevisionRecord {
	rec := putRecord(ns, path, main, sub, value, 1, main)
	rec.Lease = lease

	return rec
}

// deleteRecord is the tombstone a delete of ns/path at (main, sub) leaves.
func deleteRecord(ns, path string, main, sub int64) *domain.RevisionRecord {
	return &domain.RevisionRecord{
		Key:     domain.KeyRef{Namespace: ns, Path: path},
		Rev:     domain.Revision{Main: main, Sub: sub},
		Deleted: true,
	}
}
