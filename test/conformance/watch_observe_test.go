package conformance_test

import (
	"context"
	"time"

	"github.com/stretchr/testify/require"
	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

type eventObs struct {
	Type   string `json:"type"`
	Kv     *kvObs `json:"kv"`
	PrevKv *kvObs `json:"prevKv,omitempty"`
}

// watchItem is one unit of what a watch delivered, in delivery order.
//
// A control response (created, canceled, progress, compaction) is one item
// with its header revision. Events are one item per revision: etcd may batch
// several revisions into one response depending on timing, which the etcd
// contract does not fix, but it never splits one revision across responses —
// an item whose events continue a revision from the previous response is
// marked Split.
type watchItem struct {
	Created      bool       `json:"created,omitempty"`
	Canceled     bool       `json:"canceled,omitempty"`
	CancelReason string     `json:"cancelReason,omitempty"`
	CompactRev   string     `json:"compactRev,omitempty"`
	Err          string     `json:"err,omitempty"`
	Progress     bool       `json:"progress,omitempty"`
	Rev          string     `json:"rev,omitempty"`
	Events       []eventObs `json:"events,omitempty"`
	Split        bool       `json:"split,omitempty"`
}

// watchLog accumulates the items of one watch across a drain.
type watchLog struct {
	Items    []watchItem `json:"items,omitempty"`
	Closed   bool        `json:"closed,omitempty"`
	TimedOut bool        `json:"timedOut,omitempty"`
	lastRev  int64
}

func (e *env) event(ev *mvccpb.Event) eventObs {
	return eventObs{Type: ev.GetType().String(), Kv: e.kv(ev.GetKv()), PrevKv: e.kv(ev.GetPrevKv())}
}

// addResponse appends one watch response (clientv3 or raw) to the log.
func (e *env) addResponse(l *watchLog, hdr *pb.ResponseHeader, ctl watchItem, events []*mvccpb.Event) {
	if ctl.Created || ctl.Canceled || ctl.Progress || ctl.CompactRev != "" || ctl.Err != "" {
		ctl.Rev = e.headerRev(hdr)
		l.Items = append(l.Items, ctl)
	}

	first := true

	for _, ev := range events {
		rev := ev.GetKv().GetModRevision()
		n := len(l.Items)

		if n > 0 && l.lastRev == rev && !first {
			l.Items[n-1].Events = append(l.Items[n-1].Events, e.event(ev))

			continue
		}

		item := watchItem{Events: []eventObs{e.event(ev)}}
		if first && l.lastRev == rev {
			item.Split = true
		}

		l.Items = append(l.Items, item)
		l.lastRev = rev
		first = false
	}
}

func (e *env) addWatchResp(l *watchLog, r *clientv3.WatchResponse) {
	ctl := watchItem{
		Created:      r.Created,
		Canceled:     r.Canceled,
		CancelReason: r.CancelReason,
		Progress:     r.IsProgressNotify(),
	}

	if r.CompactRevision != 0 {
		ctl.CompactRev = e.normRev(r.CompactRevision)
	}

	if err := r.Err(); err != nil {
		ctl.Err = errObs(err)
	}

	e.addResponse(l, r.Header, ctl, r.Events)
}

// watch opens a watch with a created notification and records what arrives
// up to and including the first response under step (normally one created
// item; a refused watch shows up as canceled). Waiting for the created
// response guarantees later writes are seen by the watch.
func (e *env) watch(
	ctx context.Context,
	step, key string,
	opts ...clientv3.OpOption,
) clientv3.WatchChan {
	e.t.Helper()

	wch := e.cli.Watch(ctx, key, append(opts, clientv3.WithCreatedNotify())...)

	var l watchLog

	select {
	case r, ok := <-wch:
		if !ok {
			l.Closed = true

			break
		}

		e.addWatchResp(&l, &r)
	case <-time.After(syncTimeout):
		l.TimedOut = true
	}

	e.record(step, l)

	return wch
}

// readUntil collects responses until stop reports true for one, the channel
// closes or syncTimeout passes.
func (e *env) readUntil(wch clientv3.WatchChan, stop func(*clientv3.WatchResponse) bool) watchLog {
	var l watchLog

	deadline := time.After(syncTimeout)

	for {
		select {
		case r, ok := <-wch:
			if !ok {
				l.Closed = true

				return l
			}

			e.addWatchResp(&l, &r)

			if stop(&r) {
				return l
			}
		case <-deadline:
			l.TimedOut = true

			return l
		}
	}
}

// atRevision stops at the first response carrying an event written at rev.
// Sentinels are identified by the revision their write returned, not by key,
// so a replayed event on the same key can never be mistaken for one.
func atRevision(rev int64) func(*clientv3.WatchResponse) bool {
	return func(r *clientv3.WatchResponse) bool {
		for _, ev := range r.Events {
			if ev.GetKv().GetModRevision() == rev {
				return true
			}
		}

		return false
	}
}

// writeSentinel puts then deletes key (inside the watched range) and returns
// the revisions of the put and of the delete.
func (e *env) writeSentinel(key string) (int64, int64) {
	e.t.Helper()

	p, err := e.cli.Put(e.ctx, key, "sentinel")
	require.NoErrorf(e.t, err, "%s: sentinel put", e.server)

	d, err := e.cli.Delete(e.ctx, key)
	require.NoErrorf(e.t, err, "%s: sentinel delete", e.server)

	return p.Header.GetRevision(), d.Header.GetRevision()
}

// sync writes a sentinel (put, then delete) to key, which must fall inside
// the watched range, and records everything the watch delivers until the
// sentinel's event arrives: the DELETE, or the PUT when want is "PUT" (a
// watch that filters deletes). Anything the server delivers before the
// sentinel — including late or unexpected events — is therefore in the
// record, without guessing a quiet period.
func (e *env) sync(step string, wch clientv3.WatchChan, key, want string) {
	e.t.Helper()

	e.syncAll(step, key, want, wch)
}

// syncAll is sync for several watches over the same range, sharing one
// sentinel. With more than one watch the steps are suffixed _a, _b, ….
func (e *env) syncAll(step, key, want string, wchs ...clientv3.WatchChan) {
	e.t.Helper()

	putRev, delRev := e.writeSentinel(key)

	target := delRev
	if want == "PUT" {
		target = putRev
	}

	for i, wch := range wchs {
		name := step
		if len(wchs) > 1 {
			name = step + "_" + string(rune('a'+i))
		}

		e.record(name, e.readUntil(wch, atRevision(target)))
	}
}

// syncEach is syncAll for watches that filter differently: wants[i] is the
// sentinel event type watch i can see.
func (e *env) syncEach(steps []string, key string, wants []string, wchs ...clientv3.WatchChan) {
	e.t.Helper()

	putRev, delRev := e.writeSentinel(key)

	for i, wch := range wchs {
		target := delRev
		if wants[i] == "PUT" {
			target = putRev
		}

		e.record(steps[i], e.readUntil(wch, atRevision(target)))
	}
}

// awaitProgress records responses until the first progress notification
// (or syncTimeout).
func (e *env) awaitProgress(step string, wch clientv3.WatchChan) {
	e.t.Helper()

	e.record(step, e.readUntil(wch, func(r *clientv3.WatchResponse) bool { return r.IsProgressNotify() }))
}

// rawStream is a raw etcd Watch stream, for what clientv3 hides: watch IDs,
// server-side cancel responses, fragments.
type rawStream struct {
	stream pb.Watch_WatchClient
	resps  chan *pb.WatchResponse
	errs   chan error
}

func (e *env) rawWatchStream(ctx context.Context) (*rawStream, error) {
	stream, err := pb.NewWatchClient(e.cli.ActiveConnection()).Watch(ctx)
	if err != nil {
		return nil, err
	}

	rs := &rawStream{stream: stream, resps: make(chan *pb.WatchResponse, 64), errs: make(chan error, 1)}

	go func() {
		for {
			r, err := stream.Recv()
			if err != nil {
				rs.errs <- err

				return
			}

			rs.resps <- r
		}
	}()

	return rs, nil
}

type rawItem struct {
	WatchID      int64      `json:"watchId"`
	Created      bool       `json:"created,omitempty"`
	Canceled     bool       `json:"canceled,omitempty"`
	CancelReason string     `json:"cancelReason,omitempty"`
	CompactRev   string     `json:"compactRev,omitempty"`
	Fragment     bool       `json:"fragment,omitempty"`
	Rev          string     `json:"rev,omitempty"`
	Events       []eventObs `json:"events,omitempty"`
}

type rawLog struct {
	Items    []rawItem `json:"items,omitempty"`
	Err      string    `json:"err,omitempty"`
	TimedOut bool      `json:"timedOut,omitempty"`
}

func (e *env) rawItem(r *pb.WatchResponse) rawItem {
	it := rawItem{
		WatchID:      r.GetWatchId(),
		Created:      r.GetCreated(),
		Canceled:     r.GetCanceled(),
		CancelReason: r.GetCancelReason(),
		Fragment:     r.GetFragment(),
	}

	if r.GetCompactRevision() != 0 {
		it.CompactRev = e.normRev(r.GetCompactRevision())
	}

	// Event responses' header revision depends on batching timing; only
	// control responses carry a deterministic one.
	if len(r.GetEvents()) == 0 {
		it.Rev = e.headerRev(r.GetHeader())
	}

	for _, ev := range r.GetEvents() {
		it.Events = append(it.Events, e.event(ev))
	}

	return it
}

// rawReadUntil records raw responses until stop is true for the last one.
func (e *env) rawReadUntil(rs *rawStream, stop func(*pb.WatchResponse) bool) rawLog {
	var l rawLog

	deadline := time.After(syncTimeout)

	for {
		select {
		case r := <-rs.resps:
			l.Items = append(l.Items, e.rawItem(r))

			if stop(r) {
				return l
			}
		case err := <-rs.errs:
			l.Err = errObs(err)

			return l
		case <-deadline:
			l.TimedOut = true

			return l
		}
	}
}

func hasEventOn(key string) func(*pb.WatchResponse) bool {
	return func(r *pb.WatchResponse) bool {
		for _, ev := range r.GetEvents() {
			if string(ev.GetKv().GetKey()) == key {
				return true
			}
		}

		return false
	}
}
