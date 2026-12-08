package etcdv3_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.etcd.io/etcd/api/v3/etcdserverpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

func TestWatchServer_ProgressNotify(t *testing.T) {
	t.Parallel()

	const interval = 20 * time.Millisecond

	event := domain.WatchEvent{
		Type: domain.EventTypeCreated, Path: "/foo", Namespace: "default", Revision: 7,
		Config: &domain.Config{
			Path: "/foo", Namespace: "default", Content: "v", Revision: 7, CreateRevision: 7, Version: 1,
		},
	}

	tests := []struct {
		name     string
		progress bool
		// act runs once the watch is created and subscribed.
		act func(pub *fakeWatchPublisher)
		// want is what each response after the Created ack must be: an event
		// response (events > 0) or a progress one, at a header revision.
		want []wantResp
	}{
		{
			name:     "an idle watcher is told the published revision",
			progress: true,
			// A write elsewhere: nothing reaches this watcher, but the client
			// may resume past it.
			act:  func(pub *fakeWatchPublisher) { pub.publishRevision(12) },
			want: []wantResp{{rev: 12}},
		},
		{
			name:     "nothing published reports the revision the watch started at",
			progress: true,
			act:      func(*fakeWatchPublisher) {},
			want:     []wantResp{{rev: 3}},
		},
		{
			name:     "an event goes out before any progress that covers it",
			progress: true,
			act:      func(pub *fakeWatchPublisher) { pub.push(event) },
			want:     []wantResp{{rev: 7, events: 1}, {rev: 7}},
		},
		{
			name:     "a watcher without progress_notify is never notified",
			progress: false,
			act:      func(pub *fakeWatchPublisher) { pub.publishRevision(12) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, testAuthz()).
				WithProgressNotifyInterval(interval)

			ctx, cancel := context.WithCancel(context.Background())
			stream := newFakeStream(ctx)

			done := make(chan error, 1)
			go func() { done <- ws.Watch(stream) }()

			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
					CreateRequest: &etcdserverpb.WatchCreateRequest{
						Key:            []byte("/default/"),
						RangeEnd:       []byte("/default0"),
						ProgressNotify: tt.progress,
					},
				},
			})

			created := waitForResps(t, stream, 1)[0]
			waitForSubscriptions(t, pub, 1)
			tt.act(pub)

			if len(tt.want) == 0 {
				time.Sleep(5 * interval)
				assert.Len(t, stream.snapshotResps(), 1, "only the Created ack")
			} else {
				resps := waitForResps(t, stream, 1+len(tt.want))
				for i, want := range tt.want {
					got := resps[1+i]
					assert.Equal(t, created.GetWatchId(), got.GetWatchId(), "response %d", i)
					assert.Len(t, got.GetEvents(), want.events, "response %d", i)
					assert.Equal(t, want.rev, got.GetHeader().GetRevision(), "response %d", i)
				}
			}

			cancel()
			awaitWatchExit(t, done)
		})
	}
}

// wantResp describes one expected WatchResponse: its header revision and how
// many events it carries (zero for a progress notification).
type wantResp struct {
	rev    int64
	events int
}
