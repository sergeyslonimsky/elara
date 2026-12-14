package etcdv3_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// duplicateWatchIDReason is etcd's mvcc.ErrWatcherDuplicateID message, sent as
// the CancelReason of a create naming a watch ID the stream already holds.
const duplicateWatchIDReason = "mvcc: duplicate watch ID provided on the WatchStream"

// watchAck is the part of a create or cancel response the ID tests pin.
type watchAck struct {
	WatchID      int64
	Created      bool
	Canceled     bool
	CancelReason string
}

func createReq(watchID int64, key string) *etcdserverpb.WatchRequest {
	return &etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte(key), WatchId: watchID},
		},
	}
}

func cancelReq(watchID int64) *etcdserverpb.WatchRequest {
	return &etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CancelRequest{
			CancelRequest: &etcdserverpb.WatchCancelRequest{WatchId: watchID},
		},
	}
}

func progressReq() *etcdserverpb.WatchRequest {
	return &etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_ProgressRequest{
			ProgressRequest: &etcdserverpb.WatchProgressRequest{},
		},
	}
}

// TestWatchServer_WatchIDs checks that watch IDs on a stream are handed out
// the way etcd's mvcc watch stream does: auto IDs count from 0 and skip IDs in
// use, a requested ID is honoured unless taken, a refused create does not
// consume an ID, and a cancel of an unknown ID is not answered.
func TestWatchServer_WatchIDs(t *testing.T) {
	t.Parallel()

	created := func(id int64) watchAck { return watchAck{WatchID: id, Created: true} }
	canceled := func(id int64) watchAck { return watchAck{WatchID: id, Canceled: true} }
	duplicate := watchAck{WatchID: -1, Created: true, Canceled: true, CancelReason: duplicateWatchIDReason}

	tests := []struct {
		name string
		reqs []*etcdserverpb.WatchRequest
		want []watchAck
		// wantSubscriptions is the number of watches that subscribed: only
		// the accepted creates do.
		wantSubscriptions int
	}{
		{
			name: "auto IDs count from 0",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(0, "/default/a"),
				createReq(0, "/default/b"),
				createReq(0, "/default/c"),
			},
			want:              []watchAck{created(0), created(1), created(2)},
			wantSubscriptions: 3,
		},
		{
			name: "requested ID is honoured and leaves the auto counter alone",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(7, "/default/a"),
				createReq(0, "/default/b"),
			},
			want:              []watchAck{created(7), created(0)},
			wantSubscriptions: 2,
		},
		{
			name: "auto counter skips an ID taken by a requested one",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(0, "/default/a"),
				createReq(1, "/default/b"),
				createReq(0, "/default/c"),
			},
			want:              []watchAck{created(0), created(1), created(2)},
			wantSubscriptions: 3,
		},
		{
			name: "duplicate requested ID is rejected",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(5, "/default/a"),
				createReq(5, "/default/b"),
			},
			want:              []watchAck{created(5), duplicate},
			wantSubscriptions: 1,
		},
		{
			name: "requested ID held by an auto-assigned watch is rejected",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(0, "/default/a"),
				createReq(0, "/default/b"),
				createReq(1, "/default/c"),
			},
			want:              []watchAck{created(0), created(1), duplicate},
			wantSubscriptions: 2,
		},
		{
			name: "requested ID is free again once its watch is cancelled",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(4, "/default/a"),
				cancelReq(4),
				createReq(4, "/default/b"),
			},
			want:              []watchAck{created(4), canceled(4), created(4)},
			wantSubscriptions: 2,
		},
		{
			name: "auto counter does not reuse the ID of a cancelled watch",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(0, "/default/a"),
				cancelReq(0),
				createReq(0, "/default/b"),
			},
			want:              []watchAck{created(0), canceled(0), created(1)},
			wantSubscriptions: 2,
		},
		{
			name: "refused create does not consume an ID",
			reqs: []*etcdserverpb.WatchRequest{
				createReq(0, "/default/a"),
				createReq(0, "bad"),
				createReq(0, "/default/b"),
			},
			want: []watchAck{
				created(0),
				{WatchID: -1, Created: true, Canceled: true, CancelReason: `invalid watch key: "bad"`},
				created(1),
			},
			wantSubscriptions: 2,
		},
		{
			name: "cancel of an unknown ID is not answered",
			reqs: []*etcdserverpb.WatchRequest{
				cancelReq(3),
				createReq(0, "/default/a"),
			},
			want:              []watchAck{created(0)},
			wantSubscriptions: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, testAuthz())

			stream := newFakeStream(t.Context())
			done := make(chan error, 1)
			go func() { done <- ws.Watch(stream) }()

			for _, req := range tt.reqs {
				stream.pushReq(req)
			}
			// The stream handles requests in order, so once the progress
			// response arrives every earlier request has been answered.
			stream.pushReq(progressReq())

			resps := waitForResps(t, stream, len(tt.want)+1)
			require.Len(t, resps, len(tt.want)+1, "one response per answered request, then the progress one")

			progress := resps[len(tt.want)]
			assert.Equal(t, int64(-1), progress.GetWatchId(), "the progress response comes last")
			assert.False(t, progress.GetCreated())
			assert.False(t, progress.GetCanceled())

			got := make([]watchAck, 0, len(tt.want))
			for _, r := range resps[:len(tt.want)] {
				got = append(got, watchAck{
					WatchID:      r.GetWatchId(),
					Created:      r.GetCreated(),
					Canceled:     r.GetCanceled(),
					CancelReason: r.GetCancelReason(),
				})
			}

			assert.Equal(t, tt.want, got)
			require.Eventually(t, func() bool { return pub.subscribeCalls() == tt.wantSubscriptions },
				time.Second, 5*time.Millisecond, "only accepted creates subscribe")

			stream.close()
			awaitWatchExit(t, done)
		})
	}
}

// TestWatchServer_Fragment checks that a response to a watcher created with
// fragment is split once it reaches the configured size, while a watcher on
// the same stream without fragment gets the same events in one response.
func TestWatchServer_Fragment(t *testing.T) {
	t.Parallel()

	// Each event is well over half the limit, so every fragment holds exactly
	// one event.
	const fragmentBytes = 150

	bigPut := func(path string) domain.WatchEvent {
		ev := putWatchEvent("default", path, 5)
		ev.Config.Content = strings.Repeat("x", 100)

		return ev
	}

	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 4}, pub, testAuthz()).WithFragmentBytes(fragmentBytes)

	stream := newFakeStream(t.Context())
	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key: []byte("/default/"), RangeEnd: []byte("/default0"), Fragment: true,
			},
		},
	})
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key: []byte("/default/"), RangeEnd: []byte("/default0"),
			},
		},
	})

	acks := waitForResps(t, stream, 2)
	require.Equal(t, int64(0), acks[0].GetWatchId(), "the fragment watcher")
	require.Equal(t, int64(1), acks[1].GetWatchId(), "the plain watcher")
	waitForSubscriptions(t, pub, 2)

	pub.pushBatch(bigPut("/a"), bigPut("/b"), bigPut("/c"))

	// 3 fragments for the fragment watcher, 1 response for the plain one.
	waitForResps(t, stream, 2+3+1)
	require.Never(t, func() bool { return len(stream.snapshotResps()) > 2+3+1 },
		50*time.Millisecond, 5*time.Millisecond, "nothing beyond the fragments and the plain response")

	type delivered struct {
		Fragment bool
		Revision int64
		Events   []deliveredEvent
	}

	byWatch := map[int64][]delivered{}
	for _, r := range stream.snapshotResps()[2:] {
		byWatch[r.GetWatchId()] = append(byWatch[r.GetWatchId()], delivered{
			Fragment: r.GetFragment(),
			Revision: r.GetHeader().GetRevision(),
			Events:   watchedEvents(r),
		})
	}

	put := func(key string) []deliveredEvent { return []deliveredEvent{{Type: mvccpb.PUT, Key: key}} }

	assert.Equal(t, map[int64][]delivered{
		0: {
			{Fragment: true, Revision: 5, Events: put("/default/a")},
			{Fragment: true, Revision: 5, Events: put("/default/b")},
			{Fragment: false, Revision: 5, Events: put("/default/c")},
		},
		1: {
			{Fragment: false, Revision: 5, Events: []deliveredEvent{
				{Type: mvccpb.PUT, Key: "/default/a"},
				{Type: mvccpb.PUT, Key: "/default/b"},
				{Type: mvccpb.PUT, Key: "/default/c"},
			}},
		},
	}, byWatch)

	stream.close()
	awaitWatchExit(t, done)
}
