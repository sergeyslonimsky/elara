package etcdv3

import (
	"errors"
	"sync"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"google.golang.org/protobuf/proto"
)

// autoWatchID is clientv3.AutoWatchID: a create request with this watch ID
// asks the server to pick one.
const autoWatchID = 0

// errDuplicateWatchID is etcd's mvcc.ErrWatcherDuplicateID, which it sends as
// the CancelReason of a create request naming a watch ID already in use.
var errDuplicateWatchID = errors.New("mvcc: duplicate watch ID provided on the WatchStream")

// streamWatchers holds the watchers of one Watch stream by ID and hands out
// IDs the way etcd's watch stream does.
type streamWatchers struct {
	mu     sync.Mutex
	byID   map[int64]*watcher
	nextID int64
}

func newStreamWatchers() *streamWatchers {
	return &streamWatchers{byID: make(map[int64]*watcher)}
}

// assignID returns the ID a new watcher gets. A requested ID other than
// autoWatchID is used as is, unless a watcher on the stream holds it. Otherwise
// the stream's counter, starting at 0, is advanced past the IDs in use, so a
// client mixing requested and assigned IDs never gets a duplicate.
//
// The ID is reserved only once add stores the watcher; the stream reads its
// requests one at a time, so no other create runs in between.
func (sw *streamWatchers) assignID(requested int64) (int64, error) {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	if requested != autoWatchID {
		if _, taken := sw.byID[requested]; taken {
			return 0, errDuplicateWatchID
		}

		return requested, nil
	}

	for sw.byID[sw.nextID] != nil {
		sw.nextID++
	}

	id := sw.nextID
	sw.nextID++

	return id, nil
}

func (sw *streamWatchers) add(w *watcher) {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	if sw.byID != nil {
		sw.byID[w.id] = w
	}
}

func (sw *streamWatchers) remove(id int64) (*watcher, bool) {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	w, ok := sw.byID[id]
	delete(sw.byID, id)

	return w, ok
}

// drain returns every watcher and makes any later add a no-op: the stream is
// over.
func (sw *streamWatchers) drain() []*watcher {
	sw.mu.Lock()
	defer sw.mu.Unlock()

	out := make([]*watcher, 0, len(sw.byID))
	for _, w := range sw.byID {
		out = append(out, w)
	}

	sw.byID = nil

	return out
}

// fragmentingSend wraps send for a watcher created with fragment: a response
// of at least maxBytes with more than one event is split as etcd's
// sendFragments splits it — each fragment takes events until the next one
// would bring it to maxBytes (but always at least one), every fragment but the
// last has Fragment set, and all carry the response's header and watch ID.
func fragmentingSend(
	send func(*etcdserverpb.WatchResponse) error,
	maxBytes int,
) func(*etcdserverpb.WatchResponse) error {
	return func(resp *etcdserverpb.WatchResponse) error {
		if proto.Size(resp) < maxBytes || len(resp.GetEvents()) < 2 {
			return send(resp)
		}

		events := resp.GetEvents()

		for idx := 0; idx < len(events); {
			cur := &etcdserverpb.WatchResponse{
				Header:          resp.GetHeader(),
				WatchId:         resp.GetWatchId(),
				Created:         resp.GetCreated(),
				Canceled:        resp.GetCanceled(),
				CompactRevision: resp.GetCompactRevision(),
				CancelReason:    resp.GetCancelReason(),
				// Set while sizing, as etcd sizes it; cleared on the last one.
				Fragment: true,
			}

			taken := make([]*mvccpb.Event, 0, len(events)-idx)

			for _, ev := range events[idx:] {
				taken = append(taken, ev)
				cur.Events = taken

				if len(taken) > 1 && proto.Size(cur) >= maxBytes {
					taken = taken[:len(taken)-1]

					break
				}

				idx++
			}

			cur.Events = taken
			cur.Fragment = idx < len(events)

			if err := send(cur); err != nil {
				return err
			}
		}

		return nil
	}
}
