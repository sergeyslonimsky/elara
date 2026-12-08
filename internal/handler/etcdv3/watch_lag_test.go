package etcdv3_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// A watcher on one key falls behind after it has seen revisions 1–3, of which
// only 1 was its key. It catches up after the last revision it saw (3), not
// the last one it sent (1): a compaction to 3 removed nothing it needs.
func TestWatchServer_LaggedWatcherCatchesUpAfterLastRevisionSeen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// compacted is the compact revision when the watcher catches up.
		compacted   int64
		wantRevs    []int64
		wantCompact int64
	}{
		{
			name:      "compaction below the catch-up point: caught up",
			compacted: 3,
			wantRevs:  []int64{1, 4},
		},
		{
			name:        "catch-up point compacted: cancelled with the compact revision",
			compacted:   5,
			wantRevs:    []int64{1},
			wantCompact: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{}
			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

			ctx, cancel := context.WithCancel(t.Context())
			stream := newFakeStream(ctx)

			done := make(chan error, 1)
			go func() { done <- ws.Watch(stream) }()

			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
					CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/a")},
				},
			})

			waitForResps(t, stream, 1)
			waitForSubscriptions(t, pub, 1)

			pub.push(putEvent("/a", 1))
			// The watcher has replayed and is live once it sent revision 1, so
			// the store can change under it from here on.
			waitForResps(t, stream, 2)

			repo.rev = 6
			repo.compacted = tt.compacted
			repo.records = []*domain.RevisionRecord{putRecord("default", "/a", 4, 0, "v4", 2, 1)}

			pub.push(putEvent("/b", 2))
			pub.push(putEvent("/b", 3))
			pub.lag()

			resps := waitForResps(t, stream, 3)
			last := resps[2]

			var gotRevs []int64

			for _, resp := range resps[1:] {
				for _, ev := range resp.GetEvents() {
					gotRevs = append(gotRevs, ev.GetKv().GetModRevision())
				}
			}

			assert.Equal(t, tt.wantRevs, gotRevs)
			assert.Equal(t, tt.wantCompact != 0, last.GetCanceled())
			assert.Equal(t, tt.wantCompact, last.GetCompactRevision())

			if tt.wantCompact == 0 {
				require.Equal(t, 2, pub.subscribeCalls(), "subscribed again to go live after the catch-up")
			}

			cancel()
			awaitWatchExit(t, done)
		})
	}
}

func putEvent(path string, rev int64) domain.WatchEvent {
	return domain.WatchEvent{
		Type:      domain.EventTypeUpdated,
		Path:      path,
		Namespace: "default",
		Revision:  rev,
		Config: &domain.Config{
			Path: path, Namespace: "default",
			Content: "v", Revision: rev, CreateRevision: 1, Version: 1,
		},
	}
}
