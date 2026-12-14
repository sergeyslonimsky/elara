package etcdv3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// WatchRepo is the storage surface the Watch server needs.
type WatchRepo interface {
	CurrentRevisionValue(ctx context.Context) (int64, error)
	// ListRevisionRecords returns the records of the changes after main
	// revision sinceRevision in commit order, never splitting a revision,
	// with the store's bounds read in the same transaction; withPrev also
	// resolves each change's previous state.
	ListRevisionRecords(
		ctx context.Context,
		sinceRevision int64,
		limit int,
		withPrev bool,
	) (domain.RevisionPage, error)
}

// WatchPublisher is the pub/sub surface for realtime events. Each value
// received holds the events of one revision, which etcd delivers in one
// WatchResponse. Once the channel is closed, err reports domain.ErrWatchLagged
// if the publisher ended the subscription because the watcher fell behind.
type WatchPublisher interface {
	SubscribeBatches(
		ctx context.Context,
		pathPrefix, namespace string,
	) (<-chan []domain.WatchEvent, func(), func() error)
	// PublishedRevision is the highest revision whose events are already in
	// every subscription's channel. A watcher that reads it and then drains
	// its channel has seen all of its events up to that revision, which is
	// what a progress notification promises the client.
	PublishedRevision() int64
}

// WatchTracker is the optional surface for the monitor registry. WatchServer
// uses it to maintain per-connection active-watch detail. May be nil.
type WatchTracker interface {
	RegisterWatch(connID string, w domain.ActiveWatch)
	UnregisterWatch(connID string, watchID int64)
}

// ConnIDExtractor pulls the per-connection ID out of a stream context.
// Decoupled from the transport package so etcdv3 has no transport dependency.
type ConnIDExtractor func(ctx context.Context) string

type WatchServer struct {
	etcdserverpb.UnimplementedWatchServer

	repo      WatchRepo
	publisher WatchPublisher
	authz     Authorizer
	tracker   WatchTracker
	connID    ConnIDExtractor

	// progressInterval paces the progress notifications of watchers created
	// with progress_notify; see WithProgressNotifyInterval.
	progressInterval time.Duration

	// fragmentBytes is the size at which a response to a watcher created with
	// fragment is split; see WithFragmentBytes.
	fragmentBytes int
}

const (
	// defaultProgressNotifyInterval is etcd's default for
	// --experimental-watch-progress-notify-interval.
	defaultProgressNotifyInterval = 10 * time.Minute

	// defaultFragmentBytes is the size at which etcd fragments a watch
	// response by default: its --max-request-bytes default (1.5 MiB) plus the
	// 512 KiB it allows for gRPC overhead.
	defaultFragmentBytes = 3*512*1024 + 512*1024
)

func NewWatchServer(repo WatchRepo, publisher WatchPublisher, authz Authorizer) *WatchServer {
	return &WatchServer{
		repo:             repo,
		publisher:        publisher,
		authz:            authz,
		progressInterval: defaultProgressNotifyInterval,
		fragmentBytes:    defaultFragmentBytes,
	}
}

// WithFragmentBytes sets the size at which a response to a watcher created
// with fragment is split into fragments, etcd's --max-request-bytes plus its
// gRPC overhead allowance. A non-positive size keeps the default.
func (s *WatchServer) WithFragmentBytes(size int) *WatchServer {
	if size > 0 {
		s.fragmentBytes = size
	}

	return s
}

// WithTracker enables per-connection active-watch tracking via the supplied
// tracker. extractor returns the connection ID for a stream context; if nil,
// tracking is silently disabled.
func (s *WatchServer) WithTracker(tracker WatchTracker, extractor ConnIDExtractor) *WatchServer {
	s.tracker = tracker
	s.connID = extractor

	return s
}

// WithProgressNotifyInterval sets how often a watcher created with
// progress_notify is sent the current revision when no event reached it in the
// last interval, as etcd does. A non-positive interval keeps the default.
func (s *WatchServer) WithProgressNotifyInterval(interval time.Duration) *WatchServer {
	if interval > 0 {
		s.progressInterval = interval
	}

	return s
}

type watcher struct {
	id int64
	// keys is the requested [key, range_end) range; events outside it are
	// dropped in matchesKey.
	keys        domain.KeyRange
	prevKv      bool
	progress    bool
	cancel      context.CancelFunc
	unsubscribe func()

	// noPut / noDelete mirror WatchCreateRequest.filters (NOPUT, NODELETE):
	// events of a filtered type are dropped server-side, for live events and
	// StartRevision replay alike, exactly as etcd does.
	noPut, noDelete bool

	// readable asks whether the caller, as authenticated at creation time, may
	// read a key: nil if so, a domain.ErrForbidden refusal if not, any other
	// error if the question could not be answered. Re-checked per event in
	// matchesKey as defense-in-depth against the publisher-side subscribe
	// filter drifting from the originally granted scope. Required: a watcher
	// without it matches nothing.
	readable func(ref domain.KeyRef) error

	// tracked carries the connID this watcher was registered against, or "" if
	// not tracked. release() is idempotent against this state — cleared after
	// the first release so a double-release doesn't double-unregister.
	tracked string

	// canceled is set by whichever side first tells the client this watch is
	// cancelled — a client CancelRequest or cancelOnAuthzError — so the client
	// gets exactly one Canceled response for it.
	canceled atomic.Bool
}

// invalidWatchID is clientv3.InvalidWatchID: the watch ID etcd puts on a
// response that belongs to no watcher — a progress response for the whole
// stream, or a create request that was refused.
const invalidWatchID = -1

// watchRejectedError marks a create request refused before the watcher existed
// (undecodable key, permission denial, storage failure). It cancels that one
// watch; any other error from createWatcher is the stream failing.
type watchRejectedError struct {
	err error
}

func (e *watchRejectedError) Error() string { return e.err.Error() }

func (e *watchRejectedError) Unwrap() error { return e.err }

// errNoReadScope is a watcher built without its per-event read check — a
// wiring bug, treated like an authorizer that cannot answer.
var errNoReadScope = errors.New("watcher has no read scope")

// watchAuthzCancelReason is what a client sees when its watch is ended because
// an event could not be authorized; the cause goes to the server log.
const watchAuthzCancelReason = "etcdserver: watch cancelled: authorization unavailable"

// watchAuthzError marks an event the server could not authorize — not a
// refusal, which merely filters the event, but a failure to decide. It ends
// that one watch.
type watchAuthzError struct {
	err error
}

func (e *watchAuthzError) Error() string { return "authorize watch event: " + e.err.Error() }

func (e *watchAuthzError) Unwrap() error { return e.err }

// watchCompactedError marks a watch whose start revision lies below the
// compacted revision: the history it asks for is gone. It ends that one watch.
type watchCompactedError struct {
	startRevision, compactRevision int64
}

func (e *watchCompactedError) Error() string {
	return fmt.Sprintf("watch from revision %d, compacted %d: %v",
		e.startRevision, e.compactRevision, domain.ErrRevisionUnavailable)
}

func (e *watchCompactedError) Unwrap() error { return domain.ErrRevisionUnavailable }

func (s *WatchServer) Watch(stream etcdserverpb.Watch_WatchServer) error {
	ctx := stream.Context()
	watchers := newStreamWatchers()

	// Single send-lock — grpc streams are not safe for concurrent Send.
	var sendMu sync.Mutex

	send := func(resp *etcdserverpb.WatchResponse) error {
		sendMu.Lock()
		defer sendMu.Unlock()

		return stream.Send(resp)
	}

	defer func() {
		s.releaseWatchers(watchers.drain())
	}()

	for {
		req, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				return nil
			}

			return fmt.Errorf("recv watch request: %w", err)
		}

		if err := s.handleWatchRequest(ctx, req, watchers, send); err != nil {
			return err
		}
	}
}

func (s *WatchServer) handleWatchRequest(
	ctx context.Context,
	req *etcdserverpb.WatchRequest,
	watchers *streamWatchers,
	send func(*etcdserverpb.WatchResponse) error,
) error {
	switch r := req.GetRequestUnion().(type) {
	case *etcdserverpb.WatchRequest_CreateRequest:
		w, err := s.createWatcher(ctx, r.CreateRequest, watchers, send)
		if err != nil {
			var rejected *watchRejectedError
			if !errors.As(err, &rejected) {
				return err // the stream itself failed
			}

			return s.sendCreateRejected(ctx, rejected, send)
		}

		watchers.add(w)

	case *etcdserverpb.WatchRequest_CancelRequest:
		id := r.CancelRequest.GetWatchId()

		w, ok := watchers.remove(id)
		if !ok {
			// etcd answers nothing to a cancel of a watch ID the stream does
			// not hold.
			break
		}

		s.releaseWatcher(w)

		if !w.canceled.CompareAndSwap(false, true) {
			// The server already cancelled it and said so.
			break
		}

		rev, _ := s.repo.CurrentRevisionValue(ctx)

		if err := send(&etcdserverpb.WatchResponse{
			Header:   newHeader(rev),
			WatchId:  id,
			Canceled: true,
		}); err != nil {
			return err
		}

	case *etcdserverpb.WatchRequest_ProgressRequest:
		rev, _ := s.repo.CurrentRevisionValue(ctx)

		if err := send(&etcdserverpb.WatchResponse{
			Header:  newHeader(rev),
			WatchId: invalidWatchID,
		}); err != nil {
			return err
		}
	}

	return nil
}

// sendCreateRejected answers a create request that cannot be served the way
// etcd does: Created and Canceled together, WatchId -1 and the error message as
// CancelReason. clientv3 then closes only that watch's channel, with the reason
// mapped back to its typed error (rpctypes.ErrPermissionDenied for a denial);
// the stream and every other watch multiplexed onto it stay up.
func (s *WatchServer) sendCreateRejected(
	ctx context.Context,
	rejected *watchRejectedError,
	send func(*etcdserverpb.WatchResponse) error,
) error {
	rev, _ := s.repo.CurrentRevisionValue(ctx)

	return send(&etcdserverpb.WatchResponse{
		Header:       newHeader(rev),
		WatchId:      invalidWatchID,
		Created:      true,
		Canceled:     true,
		CancelReason: status.Convert(rejected.err).Message(),
	})
}

func (s *WatchServer) releaseWatchers(ws []*watcher) {
	for _, w := range ws {
		s.releaseWatcher(w)
	}
}

func (s *WatchServer) createWatcher(
	ctx context.Context,
	req *etcdserverpb.WatchCreateRequest,
	watchers *streamWatchers,
	send func(*etcdserverpb.WatchResponse) error,
) (*watcher, error) {
	keys, ok := parseKeyRange(req.GetKey(), req.GetRangeEnd())
	if !ok {
		bound, value := rejectedBound(req.GetKey(), req.GetRangeEnd())

		return nil, &watchRejectedError{
			err: status.Errorf(codes.InvalidArgument, "invalid watch %s: %q", bound, string(value)),
		}
	}

	if err := authorizeRange(ctx, s.authz, keys, domain.ActionRead); err != nil {
		return nil, &watchRejectedError{err: err}
	}

	// Publisher filters cheaply by namespace + pathPrefix; the fine-grained
	// single-key / cross-namespace filtering happens in matchesEvent.
	subNamespace, subPrefix := subscribeFilter(keys)

	currentRev, err := s.repo.CurrentRevisionValue(ctx)
	if err != nil {
		return nil, &watchRejectedError{err: status.Errorf(codes.Internal, "get revision: %v", err)}
	}

	id, err := watchers.assignID(req.GetWatchId())
	if err != nil {
		return nil, &watchRejectedError{err: err}
	}

	// Ack watcher creation.
	if err := send(&etcdserverpb.WatchResponse{
		Header:  newHeader(currentRev),
		WatchId: id,
		Created: true,
	}); err != nil {
		return nil, err
	}

	// Subscribe to realtime events *before* replaying history so we don't miss events.
	subCtx, cancel := context.WithCancel(ctx)
	events, release, lagged := s.publisher.SubscribeBatches(subCtx, subPrefix, subNamespace)
	sub := &liveSubscription{release: release}

	noPut, noDelete := watchFilters(req.GetFilters())

	w := &watcher{
		id:          id,
		keys:        keys,
		prevKv:      req.GetPrevKv(),
		progress:    req.GetProgressNotify(),
		noPut:       noPut,
		noDelete:    noDelete,
		cancel:      cancel,
		unsubscribe: sub.close,
		readable:    s.readScope(ctx),
	}

	s.trackWatcher(ctx, w, req)

	// The first revision the watcher reports. Without a start revision that is
	// the next one after the revision the client was just told; replaying from
	// it, rather than only listening, covers a write that committed between
	// reading currentRev and subscribing.
	from := req.GetStartRevision()
	if from <= 0 {
		from = currentRev + 1
	}

	if req.GetFragment() {
		send = fragmentingSend(send, s.fragmentBytes)
	}

	go s.runWatcher(subCtx, w, from, sub, liveFeed{events: events, lagged: lagged}, send)

	return w, nil
}

// subscribeFilter derives the publisher-side subscription filter for a watch
// request. Only a range confined to one namespace (KeyRange.Namespace) narrows
// the subscription to it; any other range — unbounded, cross-namespace, or
// starting at a bare "/{ns}" that sorts below "/{ns}-x/…" — subscribes to
// everything and is filtered per event in matchesEvent.
func subscribeFilter(keys domain.KeyRange) (string, string) {
	start := keys.Start()

	if keys.IsSingle() {
		return start.Namespace, start.Path
	}

	ns, confined := keys.Namespace()
	if !confined {
		return "", ""
	}

	// A range ending at the namespace's prefix end "/{ns}0" has an end bound
	// outside ns; any path of ns may follow the start then.
	end, _ := keys.End()
	if end.Namespace != ns {
		return ns, ""
	}

	return ns, commonPathPrefix(start.Path, end.Path)
}

// watchFilters translates the etcd filter list into the two drop flags.
// Repeated values are harmless; there are no other filter kinds in the API.
func watchFilters(filters []etcdserverpb.WatchCreateRequest_FilterType) (bool, bool) {
	var noPut, noDelete bool

	for _, f := range filters {
		switch f {
		case etcdserverpb.WatchCreateRequest_NOPUT:
			noPut = true
		case etcdserverpb.WatchCreateRequest_NODELETE:
			noDelete = true
		}
	}

	return noPut, noDelete
}

// trackWatcher registers an active-watch against the originating connection,
// if a tracker and connection ID extractor are configured.
func (s *WatchServer) trackWatcher(
	ctx context.Context,
	w *watcher,
	req *etcdserverpb.WatchCreateRequest,
) {
	if s.tracker == nil || s.connID == nil {
		return
	}

	cid := s.connID(ctx)
	if cid == "" {
		return
	}

	s.tracker.RegisterWatch(cid, domain.ActiveWatch{
		WatchID:        w.id,
		StartKey:       string(req.GetKey()),
		EndKey:         string(req.GetRangeEnd()),
		StartRevision:  req.GetStartRevision(),
		CreatedAt:      time.Now(),
		PrevKv:         req.GetPrevKv(),
		ProgressNotify: req.GetProgressNotify(),
	})
	w.tracked = cid
}

// readScope captures the caller's read scope for a watcher's per-event
// re-check. The principal is the stream's, fixed for its lifetime.
func (s *WatchServer) readScope(ctx context.Context) func(ref domain.KeyRef) error {
	principal, _ := authctx.PrincipalFromContext(ctx)

	return func(ref domain.KeyRef) error {
		keys, err := domain.SingleKeyRange(ref)
		if err != nil {
			return fmt.Errorf("event key: %w", err)
		}

		return s.authz.AuthorizeRange(ctx, principal, keys, domain.ActionRead)
	}
}

// cancelOnAuthzError ends watcher w when err is a watchAuthzError: it logs the
// cause and cancels the watch with watchAuthzCancelReason (see cancelWatch).
// It reports whether err was such an error.
func (s *WatchServer) cancelOnAuthzError(
	ctx context.Context,
	w *watcher,
	err error,
	send func(*etcdserverpb.WatchResponse) error,
) bool {
	if _, ok := errors.AsType[*watchAuthzError](err); !ok {
		return false
	}

	slog.ErrorContext(ctx, "etcd watch cancelled: event could not be authorized", "watch_id", w.id, "error", err)

	rev, _ := s.repo.CurrentRevisionValue(ctx)

	s.cancelWatch(ctx, w, &etcdserverpb.WatchResponse{
		Header:       newHeader(rev),
		WatchId:      w.id,
		Canceled:     true,
		CancelReason: watchAuthzCancelReason,
	}, send)

	return true
}

// cancelOnCompacted ends watcher w when err is a watchCompactedError, the way
// etcd ends a watch whose start revision was compacted: Canceled with the
// compacted revision as CompactRevision, no CancelReason, and header revision
// 0. clientv3 surfaces it as rpctypes.ErrCompacted on the watch channel. It
// reports whether err was such an error.
// cancelOnReplayError ends watcher w after reading the revision log failed.
// A refused or compacted read is cancelled the way etcd cancels it. Any other
// failure is cancelled too, with the reason: the watcher can no longer tell
// what it missed, and a client left with a watch nobody serves would wait for
// events forever. Nothing is sent if the watch itself has already ended.
func (s *WatchServer) cancelOnReplayError(
	ctx context.Context,
	w *watcher,
	err error,
	send func(*etcdserverpb.WatchResponse) error,
) {
	if s.cancelOnAuthzError(ctx, w, err, send) || s.cancelOnCompacted(ctx, w, err, send) {
		return
	}

	if ctx.Err() != nil {
		return
	}

	slog.WarnContext(ctx, "watch replay failed; cancelling the watch", "error", err, "watch_id", w.id)

	s.cancelWatch(ctx, w, &etcdserverpb.WatchResponse{
		Header:       newHeader(0),
		WatchId:      w.id,
		Canceled:     true,
		CancelReason: "watch replay failed",
	}, send)
}

func (s *WatchServer) cancelOnCompacted(
	ctx context.Context,
	w *watcher,
	err error,
	send func(*etcdserverpb.WatchResponse) error,
) bool {
	compacted, ok := errors.AsType[*watchCompactedError](err)
	if !ok {
		return false
	}

	s.cancelWatch(ctx, w, &etcdserverpb.WatchResponse{
		Header:          newHeader(0),
		WatchId:         w.id,
		Canceled:        true,
		CompactRevision: compacted.compactRevision,
	}, send)

	return true
}

// cancelWatch tells the client the server ended watcher w with resp, unless
// the client cancelled it first, and releases its publisher subscription —
// clientv3 drops a watch the server cancelled and never sends a CancelRequest
// for it, so waiting for one would keep the subscription for the life of the
// stream. The watcher stays in the stream's map (and the monitor) until the
// stream ends: touching those from this goroutine would race with stream
// teardown.
func (s *WatchServer) cancelWatch(
	ctx context.Context,
	w *watcher,
	resp *etcdserverpb.WatchResponse,
	send func(*etcdserverpb.WatchResponse) error,
) {
	if !w.canceled.CompareAndSwap(false, true) {
		// The client cancelled it first; it has already been told.
		return
	}

	if sendErr := send(resp); sendErr != nil {
		slog.DebugContext(ctx, "watch cancel send failed", "error", sendErr, "watch_id", w.id)
	}

	// Idempotent (sync.Once in the publisher), so a later releaseWatcher on
	// stream teardown is harmless.
	if w.unsubscribe != nil {
		w.unsubscribe()
	}

	if w.cancel != nil {
		w.cancel()
	}
}

// releaseWatcher is the single point of teardown for a watcher. Idempotent
// against repeated calls: each Register must be matched by exactly one
// Unregister, so w.tracked is cleared after the first release.
func (s *WatchServer) releaseWatcher(w *watcher) {
	if w == nil {
		return
	}

	if w.unsubscribe != nil {
		w.unsubscribe()
	}

	if w.cancel != nil {
		w.cancel()
	}

	if w.tracked != "" && s.tracker != nil {
		s.tracker.UnregisterWatch(w.tracked, w.id)
		w.tracked = "" // ensure no double-unregister
	}
}

// runWatcher sends the watcher every revision starting at from: first what the
// revision log already holds, then live events.
//
// The live subscription is opened before the log is read, so a revision
// committed meanwhile arrives both ways; lastSent drops the live copy. The same
// handover serves a watcher that falls behind: when the publisher ends its
// subscription, it subscribes again and catches up from the log after the
// last revision it sent — or is cancelled with the compact revision, as etcd
// cancels a watcher whose next revision was compacted away.
func (s *WatchServer) runWatcher(
	ctx context.Context,
	w *watcher,
	from int64,
	sub *liveSubscription,
	feed liveFeed,
	send func(*etcdserverpb.WatchResponse) error,
) {
	lastSent := from - 1

	for {
		replayed, err := s.replayHistory(ctx, w, lastSent+1, send)
		if err != nil {
			s.cancelOnReplayError(ctx, w, err, send)

			return
		}

		lastSent = max(lastSent, replayed)

		var lagged bool

		lastSent, lagged = s.forwardRealtime(ctx, w, feed, lastSent, send)
		if !lagged {
			return
		}

		slog.Debug("watch fell behind; catching up from the revision log",
			"watch_id", w.id, "from", lastSent+1)

		subNamespace, subPrefix := subscribeFilter(w.keys)
		events, release, laggedErr := s.publisher.SubscribeBatches(ctx, subPrefix, subNamespace)

		if !sub.replace(release) {
			// Released meanwhile: the watch is over.
			return
		}

		feed = liveFeed{events: events, lagged: laggedErr}
	}
}

// forwardRealtime forwards live events until the watch ends, the stream
// fails, an event cannot be authorized, or the publisher ends the
// subscription. Returns the last revision sent, and whether the subscription
// ended because the watcher fell behind.
//
// A watcher created with progress_notify is also sent a progress notification
// on every tick of its interval that follows a whole interval in which no
// event reached it — etcd's rule, which skips a tick rather than restarting
// the timer. Only a watcher that has caught up gets here, so, as in etcd, one
// still replaying history is not notified.
func (s *WatchServer) forwardRealtime(
	ctx context.Context,
	w *watcher,
	feed liveFeed,
	lastSent int64,
	send func(*etcdserverpb.WatchResponse) error,
) (int64, bool) {
	ticks, stop := s.progressTicks(w)
	defer stop()

	idle := true
	sendEvents := func(resp *etcdserverpb.WatchResponse) error {
		idle = false

		return send(resp)
	}

	for {
		var (
			open = true
			err  error
		)

		select {
		case <-ctx.Done():
			return lastSent, false

		case batch, ok := <-feed.events:
			if !ok {
				open = false

				break
			}

			lastSent, err = s.forwardBatch(w, batch, lastSent, sendEvents)

		case <-ticks:
			if !idle {
				idle = true

				continue
			}

			lastSent, open, err = s.notifyProgress(w, feed, lastSent, send)
		}

		if err != nil {
			if !s.cancelOnAuthzError(ctx, w, err, send) {
				slog.Debug("watch send failed", "error", err, "watch_id", w.id)
			}

			return lastSent, false
		}

		if !open {
			return lastSent, errors.Is(feed.lagged(), domain.ErrWatchLagged)
		}
	}
}

// progressTicks returns the channel that paces w's progress notifications and
// the function that stops it; the channel is nil, and never fires, for a
// watcher created without progress_notify.
func (s *WatchServer) progressTicks(w *watcher) (<-chan time.Time, func()) {
	if !w.progress {
		return nil, func() {}
	}

	ticker := time.NewTicker(s.progressInterval)

	return ticker.C, ticker.Stop
}

// notifyProgress tells the client every event of w up to the revision it names
// has been sent: an empty response carrying w's ID, as etcd sends it.
//
// The revision cannot simply be the store's current one: a write commits
// before its events are published, and a progress notification ahead of an
// event still on its way would move the client's resume point past it. So it
// takes the publisher's published revision, and first forwards whatever is
// already in w's channel — every event up to that revision is there by then.
// Returns the updated lastSent, which the notification also advances, and
// false if the channel turned out to be closed.
func (s *WatchServer) notifyProgress(
	w *watcher,
	feed liveFeed,
	lastSent int64,
	send func(*etcdserverpb.WatchResponse) error,
) (int64, bool, error) {
	published := s.publisher.PublishedRevision()

	for drained := false; !drained; {
		select {
		case batch, ok := <-feed.events:
			if !ok {
				return lastSent, false, nil
			}

			var err error
			if lastSent, err = s.forwardBatch(w, batch, lastSent, send); err != nil {
				return lastSent, true, err
			}
		default:
			drained = true
		}
	}

	rev := max(lastSent, published)

	if err := send(&etcdserverpb.WatchResponse{Header: newHeader(rev), WatchId: w.id}); err != nil {
		return lastSent, true, err
	}

	return rev, true, nil
}

// forwardBatch applies dedup + match filtering to the events of one revision
// and sends the ones that remain to the client in a single response, as etcd
// does. Returns the updated lastSent revision.
func (s *WatchServer) forwardBatch(
	w *watcher,
	batch []domain.WatchEvent,
	lastSent int64,
	send func(*etcdserverpb.WatchResponse) error,
) (int64, error) {
	if len(batch) == 0 {
		return lastSent, nil
	}

	// Replay already delivered this revision as a whole, so the whole batch
	// is a duplicate, not only its first event.
	rev := revisionOfEvent(batch[0])
	if rev > 0 && rev <= lastSent {
		return lastSent, nil
	}

	events := make([]*mvccpb.Event, 0, len(batch))

	for _, ev := range batch {
		matched, err := w.matchEvent(ev)
		if err != nil {
			return lastSent, err
		}

		if matched {
			events = append(events, eventToProto(ev, w.prevKv))
		}
	}

	if len(events) == 0 {
		// Nothing to send, but the revision is accounted for: a catch-up after
		// falling behind starts past it, not at the last one sent, which for a
		// narrow watch may lie far back — below a compaction that removed
		// nothing it needed.
		return max(lastSent, rev), nil
	}

	resp := &etcdserverpb.WatchResponse{
		Header:  newHeader(rev),
		WatchId: w.id,
		Events:  events,
	}

	if err := send(resp); err != nil {
		return lastSent, err
	}

	if rev > lastSent {
		lastSent = rev
	}

	return lastSent, nil
}

// replayHistory sends the history from startRevision on, read from the
// revision records page by page. Each page's bounds decide whether the history
// it continues from still exists: a start below the compacted revision fails
// with a watchCompactedError, as etcd refuses it, and so does a replay the
// retention window overtook between two pages — what it would read next may
// already be gone, and etcd cancels a watcher that falls behind compaction the
// same way. Returns the last main revision it read, sent or not (startRevision
// - 1 if there was none), which a live event must exceed to be new.
func (s *WatchServer) replayHistory(
	ctx context.Context,
	w *watcher,
	startRevision int64,
	send func(*etcdserverpb.WatchResponse) error,
) (int64, error) {
	const batchSize = 256

	since := startRevision - 1
	var lastSent int64

	for {
		if err := ctx.Err(); err != nil {
			return lastSent, fmt.Errorf("replay history: %w", err)
		}

		page, err := s.repo.ListRevisionRecords(ctx, since, batchSize, w.prevKv)
		if err != nil {
			return lastSent, fmt.Errorf("list revision records for replay: %w", err)
		}

		if since+1 < page.Bounds.Compacted {
			return lastSent, &watchCompactedError{
				startRevision:   since + 1,
				compactRevision: page.Bounds.Compacted,
			}
		}

		if len(page.Records) == 0 {
			return max(lastSent, since), nil
		}

		newLastSent, err := s.replayPage(ctx, w, page, lastSent, send)
		if err != nil {
			return newLastSent, err
		}

		lastSent = newLastSent
		since = page.Records[len(page.Records)-1].Rev.Main

		if len(page.Records) < batchSize {
			return max(lastSent, since), nil
		}
	}
}

// replayPage replays one page of revision records, one response per main
// revision. A page never splits a revision, so each run of equal main revision
// here is a whole one. Returns the (possibly updated) lastSent revision.
func (s *WatchServer) replayPage(
	ctx context.Context,
	w *watcher,
	page domain.RevisionPage,
	lastSent int64,
	send func(*etcdserverpb.WatchResponse) error,
) (int64, error) {
	records := page.Records

	for start := 0; start < len(records); {
		if err := ctx.Err(); err != nil {
			return lastSent, fmt.Errorf("replay records: %w", err)
		}

		end := start + 1
		for end < len(records) && records[end].Rev.Main == records[start].Rev.Main {
			end++
		}

		newLastSent, err := replayRevision(w, records[start:end], page.Prev, lastSent, send)
		if err != nil {
			return lastSent, err
		}

		lastSent = newLastSent
		start = end
	}

	return lastSent, nil
}

func (w *watcher) matchEvent(ev domain.WatchEvent) (bool, error) {
	if !w.acceptsType(ev.Type == domain.EventTypeDeleted) {
		return false, nil
	}

	return w.matchKey(domain.KeyRef{Namespace: ev.Namespace, Path: ev.Path})
}

func (w *watcher) matchRecord(rec *domain.RevisionRecord) (bool, error) {
	if !w.acceptsType(rec.Deleted) {
		return false, nil
	}

	return w.matchKey(rec.Key)
}

// acceptsType applies the NOPUT / NODELETE filters. Every non-delete event
// is a PUT on the wire (see eventToProto), so created and updated both count
// as puts.
func (w *watcher) acceptsType(deleted bool) bool {
	if deleted {
		return !w.noDelete
	}

	return !w.noPut
}

// matchKey rejects keys outside the originally requested [key, range_end)
// range, and keys the caller may not read. A key the authorizer refuses is
// filtered; an authorizer that cannot answer is an error, which ends the
// watch rather than silently dropping events.
func (w *watcher) matchKey(ref domain.KeyRef) (bool, error) {
	if !w.keys.Contains(ref) {
		return false, nil
	}

	if w.readable == nil {
		return false, &watchAuthzError{err: errNoReadScope}
	}

	err := w.readable(ref)

	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, domain.ErrForbidden):
		return false, nil
	default:
		return false, &watchAuthzError{err: err}
	}
}

// commonPathPrefix returns the longest shared prefix of two paths.
// Used to narrow publisher-side filtering for range watches within one namespace.
func commonPathPrefix(a, b string) string {
	n := min(len(a), len(b))

	for i := range n {
		if a[i] != b[i] {
			return a[:i]
		}
	}

	return a[:n]
}

// eventToProto converts a live event. withPrev attaches the event's previous
// pair as PrevKv; it is left out otherwise, so the value is not copied onto the
// wire for a watch that did not ask for it.
//
// A Put from the etcd write path carries the key as the write left it (ev.KV),
// which is the state its revision record holds, so a live event and a replayed
// one for the same change produce the same KeyValue. Writes that do not
// capture it (the ConnectRPC path) fall back to ev.Config, which has no lease.
func eventToProto(ev domain.WatchEvent, withPrev bool) *mvccpb.Event {
	key := domain.EncodeKey(domain.KeyRef{Namespace: ev.Namespace, Path: ev.Path})

	kv := &mvccpb.KeyValue{
		Key:         key,
		ModRevision: ev.Revision,
	}

	evType := mvccpb.PUT

	switch ev.Type {
	case domain.EventTypeDeleted:
		evType = mvccpb.DELETE
		// etcd semantics: delete events carry Version=0; ModRevision is the delete revision.
	default:
		switch {
		case ev.KV != nil:
			kv = kvPairToProto(ev.KV)
		case ev.Config != nil:
			kv.Value = []byte(ev.Config.Content)
			kv.CreateRevision = ev.Config.CreateRevision
			kv.ModRevision = ev.Config.Revision
			kv.Version = ev.Config.Version
		}
	}

	out := &mvccpb.Event{
		Type: evType,
		Kv:   kv,
	}

	if withPrev && ev.PrevKV != nil {
		out.PrevKv = kvPairToProto(ev.PrevKV)
	}

	return out
}

// replayRevision sends the records of one main revision that match the
// watcher in a single response, in the order the transaction made them, each
// with its previous state from prev as PrevKv when it has one. Returns the
// (possibly updated) lastSent revision.
func replayRevision(
	w *watcher,
	records []*domain.RevisionRecord,
	prev map[domain.Revision]*domain.RevisionRecord,
	lastSent int64,
	send func(*etcdserverpb.WatchResponse) error,
) (int64, error) {
	events := make([]*mvccpb.Event, 0, len(records))

	for _, rec := range records {
		matched, err := w.matchRecord(rec)
		if err != nil {
			return lastSent, err
		}

		if matched {
			ev := recordToEvent(rec)
			if p, ok := prev[rec.Rev]; ok {
				ev.PrevKv = recordKeyValue(p)
			}

			events = append(events, ev)
		}
	}

	if len(events) == 0 {
		return lastSent, nil
	}

	rev := records[0].Rev.Main

	if err := send(&etcdserverpb.WatchResponse{
		Header:  newHeader(rev),
		WatchId: w.id,
		Events:  events,
	}); err != nil {
		return lastSent, err
	}

	return max(lastSent, rev), nil
}

// recordToEvent is the event etcd emits for the change rec recorded: a PUT
// carrying the key exactly as the change left it, or a DELETE whose KeyValue
// holds only the key and the deleting revision.
func recordToEvent(rec *domain.RevisionRecord) *mvccpb.Event {
	if rec.Deleted {
		return &mvccpb.Event{Type: mvccpb.DELETE, Kv: &mvccpb.KeyValue{
			Key:         domain.EncodeKey(rec.Key),
			ModRevision: rec.Rev.Main,
		}}
	}

	return &mvccpb.Event{Type: mvccpb.PUT, Kv: recordKeyValue(rec)}
}

// recordKeyValue is the KeyValue of the live state record rec holds.
func recordKeyValue(rec *domain.RevisionRecord) *mvccpb.KeyValue {
	return &mvccpb.KeyValue{
		Key:            domain.EncodeKey(rec.Key),
		Value:          rec.Value,
		CreateRevision: rec.CreateRev,
		ModRevision:    rec.Rev.Main,
		Version:        rec.Version,
		Lease:          rec.Lease,
	}
}

func revisionOfEvent(ev domain.WatchEvent) int64 {
	if ev.Revision > 0 {
		return ev.Revision
	}

	if ev.Config != nil {
		return ev.Config.Revision
	}

	return 0
}
