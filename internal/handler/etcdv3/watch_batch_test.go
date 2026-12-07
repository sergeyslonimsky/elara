package etcdv3_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// deliveredEvent is the part of a delivered event these tests pin.
type deliveredEvent struct {
	Type mvccpb.Event_EventType
	Key  string
}

func watchedEvents(resp *etcdserverpb.WatchResponse) []deliveredEvent {
	out := make([]deliveredEvent, 0, len(resp.GetEvents()))
	for _, ev := range resp.GetEvents() {
		out = append(out, deliveredEvent{Type: ev.GetType(), Key: string(ev.GetKv().GetKey())})
	}

	return out
}

func putWatchEvent(ns, path string, rev int64) domain.WatchEvent {
	return domain.WatchEvent{
		Type: domain.EventTypeCreated, Path: path, Namespace: ns, Revision: rev,
		Config: &domain.Config{
			Path: path, Namespace: ns, Content: "v", Revision: rev, CreateRevision: rev, Version: 1,
		},
	}
}

func deleteWatchEvent(ns, path string, rev int64) domain.WatchEvent {
	return domain.WatchEvent{Type: domain.EventTypeDeleted, Path: path, Namespace: ns, Revision: rev}
}

// startNamespaceWatch runs Watch over the whole "default" namespace from
// startRev (0 = from now) and returns the stream, the Watch result channel and
// the stream's cancel.
func startNamespaceWatch(
	t *testing.T,
	ws *etcdv3.WatchServer,
	startRev int64,
) (*fakeWatchStream, <-chan error, context.CancelFunc) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:           []byte("/default/"),
				RangeEnd:      []byte("/default0"),
				StartRevision: startRev,
			},
		},
	})

	return stream, done, cancel
}

func TestWatchServer_LiveBatch_OneResponsePerRevision(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		batch []domain.WatchEvent
		want  []deliveredEvent
	}{
		{
			name: "every event of the revision in one response, in order",
			batch: []domain.WatchEvent{
				putWatchEvent("default", "/a", 4),
				deleteWatchEvent("default", "/b", 4),
				putWatchEvent("default", "/c", 4),
			},
			want: []deliveredEvent{
				{Type: mvccpb.PUT, Key: "/default/a"},
				{Type: mvccpb.DELETE, Key: "/default/b"},
				{Type: mvccpb.PUT, Key: "/default/c"},
			},
		},
		{
			name: "events outside the watched range are left out of the response",
			batch: []domain.WatchEvent{
				deleteWatchEvent("default", "/a", 4),
				deleteWatchEvent("other", "/b", 4),
				deleteWatchEvent("default", "/c", 4),
			},
			want: []deliveredEvent{
				{Type: mvccpb.DELETE, Key: "/default/a"},
				{Type: mvccpb.DELETE, Key: "/default/c"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, testAuthz())

			stream, done, cancel := startNamespaceWatch(t, ws, 0)

			waitForResps(t, stream, 1)
			waitForSubscriptions(t, pub, 1)

			pub.pushBatch(tt.batch...)

			resps := waitForResps(t, stream, 2)
			time.Sleep(20 * time.Millisecond)
			resps = append(resps[:0], stream.snapshotResps()...)

			require.Len(t, resps, 2, "one revision is one response")
			assert.Equal(t, int64(4), resps[1].GetHeader().GetRevision())
			assert.Equal(t, tt.want, watchedEvents(resps[1]))

			cancel()
			awaitWatchExit(t, done)
		})
	}
}

func TestWatchServer_LiveBatch_NoMatchSendsNothing(t *testing.T) {
	t.Parallel()

	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, testAuthz())

	stream, done, cancel := startNamespaceWatch(t, ws, 0)

	waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)

	pub.pushBatch(deleteWatchEvent("other", "/a", 4), deleteWatchEvent("other", "/b", 4))
	pub.pushBatch(deleteWatchEvent("default", "/c", 5))

	resps := waitForResps(t, stream, 2)
	require.Len(t, resps, 2, "a revision with no matching event produces no response")
	assert.Equal(t, int64(5), resps[1].GetHeader().GetRevision())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_LiveBatch_DroppedWhenReplayAlreadySentRevision(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{
		rev: 3,
		entries: []*domain.ChangelogEntry{
			{Revision: 3, Type: domain.EventTypeDeleted, Path: "/a", Namespace: "default"},
			{Revision: 3, Type: domain.EventTypeDeleted, Path: "/b", Namespace: "default"},
		},
	}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	stream, done, cancel := startNamespaceWatch(t, ws, 1)

	// Created + the replayed revision 3.
	waitForResps(t, stream, 2)
	waitForSubscriptions(t, pub, 1)

	// The same revision arriving live (subscribed before replay) is a
	// duplicate as a whole; the next revision is new.
	pub.pushBatch(deleteWatchEvent("default", "/a", 3), deleteWatchEvent("default", "/b", 3))
	pub.pushBatch(deleteWatchEvent("default", "/c", 4))

	resps := waitForResps(t, stream, 3)
	require.Len(t, resps, 3, "the live copy of revision 3 must be dropped")

	assert.Equal(t, int64(3), resps[1].GetHeader().GetRevision())
	assert.Equal(t, []deliveredEvent{
		{Type: mvccpb.DELETE, Key: "/default/a"},
		{Type: mvccpb.DELETE, Key: "/default/b"},
	}, watchedEvents(resps[1]))

	assert.Equal(t, int64(4), resps[2].GetHeader().GetRevision())
	assert.Equal(t, []deliveredEvent{{Type: mvccpb.DELETE, Key: "/default/c"}}, watchedEvents(resps[2]))

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_Replay_GroupsEntriesByRevision(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{
		rev: 4,
		entries: []*domain.ChangelogEntry{
			{Revision: 3, Type: domain.EventTypeCreated, Path: "/a", Namespace: "default", Version: 1},
			{Revision: 3, Type: domain.EventTypeCreated, Path: "/x", Namespace: "other", Version: 1},
			{Revision: 3, Type: domain.EventTypeCreated, Path: "/b", Namespace: "default", Version: 1},
			{Revision: 3, Type: domain.EventTypeDeleted, Path: "/c", Namespace: "default"},
			{Revision: 4, Type: domain.EventTypeDeleted, Path: "/a", Namespace: "default"},
		},
		kvAtRevision: map[string][]byte{
			kvKey(3, "default", "/a"): []byte("va"),
			kvKey(3, "default", "/b"): []byte("vb"),
		},
	}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	stream, done, cancel := startNamespaceWatch(t, ws, 1)

	resps := waitForResps(t, stream, 3)
	time.Sleep(20 * time.Millisecond)
	resps = append(resps[:0], stream.snapshotResps()...)

	require.Len(t, resps, 3, "Created + one response per replayed revision")

	assert.Equal(t, int64(3), resps[1].GetHeader().GetRevision())
	assert.Equal(t, []deliveredEvent{
		{Type: mvccpb.PUT, Key: "/default/a"},
		{Type: mvccpb.PUT, Key: "/default/b"},
		{Type: mvccpb.DELETE, Key: "/default/c"},
	}, watchedEvents(resps[1]), "the matching entries of revision 3, in the order they were made")
	assert.Equal(t, []byte("va"), resps[1].GetEvents()[0].GetKv().GetValue())
	assert.Equal(t, []byte("vb"), resps[1].GetEvents()[1].GetKv().GetValue())

	assert.Equal(t, int64(4), resps[2].GetHeader().GetRevision())
	assert.Equal(t, []deliveredEvent{{Type: mvccpb.DELETE, Key: "/default/a"}}, watchedEvents(resps[2]))

	cancel()
	awaitWatchExit(t, done)
}
