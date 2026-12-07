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

func TestWatchServer_Replay_PrevKV(t *testing.T) {
	t.Parallel()

	created := leasedPutRecord("default", "/a", 3, 0, "v1", 7)
	updated := putRecord("default", "/a", 4, 0, "v2", 2, 3)

	putV1 := &mvccpb.KeyValue{
		Key: []byte("/default/a"), Value: []byte("v1"),
		CreateRevision: 3, ModRevision: 3, Version: 1, Lease: 7,
	}
	putV2 := &mvccpb.KeyValue{
		Key: []byte("/default/a"), Value: []byte("v2"),
		CreateRevision: 3, ModRevision: 4, Version: 2,
	}
	deleted := &mvccpb.KeyValue{Key: []byte("/default/a"), ModRevision: 5}

	tests := []struct {
		name         string
		prevKv       bool
		want         []replayedResponse
		wantWithPrev []bool
	}{
		{
			name:   "prev_kv attaches the previous state from the page",
			prevKv: true,
			want: []replayedResponse{
				{Revision: 3, WatchID: 1, Events: []*mvccpb.Event{{Type: mvccpb.PUT, Kv: putV1}}},
				{Revision: 4, WatchID: 1, Events: []*mvccpb.Event{{Type: mvccpb.PUT, Kv: putV2, PrevKv: putV1}}},
				{Revision: 5, WatchID: 1, Events: []*mvccpb.Event{{Type: mvccpb.DELETE, Kv: deleted, PrevKv: putV2}}},
			},
			wantWithPrev: []bool{true},
		},
		{
			name:   "without prev_kv the previous state is neither asked for nor sent",
			prevKv: false,
			want: []replayedResponse{
				{Revision: 3, WatchID: 1, Events: []*mvccpb.Event{{Type: mvccpb.PUT, Kv: putV1}}},
				{Revision: 4, WatchID: 1, Events: []*mvccpb.Event{{Type: mvccpb.PUT, Kv: putV2}}},
				{Revision: 5, WatchID: 1, Events: []*mvccpb.Event{{Type: mvccpb.DELETE, Kv: deleted}}},
			},
			wantWithPrev: []bool{false},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{
				rev: 5,
				records: []*domain.RevisionRecord{
					created,
					updated,
					deleteRecord("default", "/a", 5, 0),
				},
				prev: map[domain.Revision]*domain.RevisionRecord{
					{Main: 4}: created,
					{Main: 5}: updated,
				},
			}
			ws := etcdv3.NewWatchServer(repo, &fakeWatchPublisher{}, testAuthz())

			stream, done, cancel := startWatch(t, ws, &etcdserverpb.WatchCreateRequest{
				Key:           []byte("/default/"),
				RangeEnd:      []byte("/default0"),
				StartRevision: 3,
				PrevKv:        tt.prevKv,
			})

			waitForResps(t, stream, 1+len(tt.want))
			time.Sleep(20 * time.Millisecond)
			resps := stream.snapshotResps()

			require.Len(t, resps, 1+len(tt.want))
			assert.True(t, resps[0].GetCreated())
			assert.Equal(t, tt.want, replayed(resps[1:]))
			assert.Equal(t, tt.wantWithPrev, repo.listWithPrevs())

			cancel()
			awaitWatchExit(t, done)
		})
	}
}

// TestWatchServer_LiveBatch_PrevKVOnlyForPrevKvWatchers runs two watches over
// the same range on one stream, one with prev_kv: only that one gets PrevKv,
// and only on the events that have a previous state.
func TestWatchServer_LiveBatch_PrevKVOnlyForPrevKvWatchers(t *testing.T) {
	t.Parallel()

	prevA := &domain.KVPair{
		Namespace: "default", Path: "/a", Value: []byte("a-old"),
		CreateRevision: 2, ModRevision: 3, Version: 1, Lease: 9,
	}
	prevB := &domain.KVPair{
		Namespace: "default", Path: "/b", Value: []byte("b-old"),
		CreateRevision: 1, ModRevision: 2, Version: 2,
	}

	updateA := putWatchEvent("default", "/a", 4)
	updateA.Type = domain.EventTypeUpdated
	updateA.PrevKV = prevA

	deleteB := deleteWatchEvent("default", "/b", 4)
	deleteB.PrevKV = prevB

	createC := putWatchEvent("default", "/c", 4)

	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, testAuthz())

	stream, done, cancel := startWatch(t, ws, &etcdserverpb.WatchCreateRequest{
		Key:      []byte("/default/"),
		RangeEnd: []byte("/default0"),
		PrevKv:   true,
	})

	waitForResps(t, stream, 1)
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/default/"),
				RangeEnd: []byte("/default0"),
			},
		},
	})
	waitForResps(t, stream, 2)
	waitForSubscriptions(t, pub, 2)

	pub.pushBatch(updateA, deleteB, createC)

	waitForResps(t, stream, 4)
	time.Sleep(20 * time.Millisecond)
	resps := stream.snapshotResps()
	require.Len(t, resps, 4)

	prevKvs := map[int64][]*mvccpb.KeyValue{}
	for _, r := range resps[2:] {
		require.Equal(t, int64(4), r.GetHeader().GetRevision())

		for _, ev := range r.GetEvents() {
			prevKvs[r.GetWatchId()] = append(prevKvs[r.GetWatchId()], ev.GetPrevKv())
		}
	}

	assert.Equal(t, map[int64][]*mvccpb.KeyValue{
		1: {
			{
				Key: []byte("/default/a"), Value: []byte("a-old"),
				CreateRevision: 2, ModRevision: 3, Version: 1, Lease: 9,
			},
			{
				Key: []byte("/default/b"), Value: []byte("b-old"),
				CreateRevision: 1, ModRevision: 2, Version: 2,
			},
			nil,
		},
		2: {nil, nil, nil},
	}, prevKvs)

	cancel()
	awaitWatchExit(t, done)
}

// startWatch runs Watch with one create request and returns the stream, the
// Watch result channel and the stream's cancel.
func startWatch(
	t *testing.T,
	ws *etcdv3.WatchServer,
	req *etcdserverpb.WatchCreateRequest,
) (*fakeWatchStream, <-chan error, context.CancelFunc) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{CreateRequest: req},
	})

	return stream, done, cancel
}
