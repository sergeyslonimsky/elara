package etcdv3_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// -----------------------------------------------------------------------------
// Fakes: stream, repo, publisher
// -----------------------------------------------------------------------------

// fakeWatchStream implements etcdserverpb.Watch_WatchServer for tests.
//
//nolint:containedctx // ctx is stored to implement the Watch_WatchServer.Context() interface method
type fakeWatchStream struct {
	ctx context.Context

	mu        sync.Mutex
	reqQueue  []*etcdserverpb.WatchRequest
	reqWaiter chan struct{}
	closed    bool

	respMu sync.Mutex
	resps  []*etcdserverpb.WatchResponse
}

func newFakeStream(ctx context.Context) *fakeWatchStream {
	return &fakeWatchStream{
		ctx:       ctx,
		reqWaiter: make(chan struct{}, 256),
	}
}

func (s *fakeWatchStream) Context() context.Context { return s.ctx }

func (s *fakeWatchStream) Send(resp *etcdserverpb.WatchResponse) error {
	s.respMu.Lock()
	defer s.respMu.Unlock()

	s.resps = append(s.resps, resp)

	return nil
}

func (s *fakeWatchStream) Recv() (*etcdserverpb.WatchRequest, error) {
	for {
		s.mu.Lock()

		if s.closed && len(s.reqQueue) == 0 {
			s.mu.Unlock()

			return nil, io.EOF
		}

		if len(s.reqQueue) > 0 {
			req := s.reqQueue[0]
			s.reqQueue = s.reqQueue[1:]
			s.mu.Unlock()

			return req, nil
		}

		s.mu.Unlock()

		select {
		case <-s.reqWaiter:
			// loop to re-check queue
		case <-s.ctx.Done():
			return nil, fmt.Errorf("recv: %w", s.ctx.Err())
		}
	}
}

// ServerStream no-op methods — unused in tests.
func (s *fakeWatchStream) SetHeader(metadata.MD) error  { return nil }
func (s *fakeWatchStream) SendHeader(metadata.MD) error { return nil }
func (s *fakeWatchStream) SetTrailer(metadata.MD)       {}
func (s *fakeWatchStream) SendMsg(any) error            { return nil }
func (s *fakeWatchStream) RecvMsg(any) error            { return nil }

// pushReq queues a request for Watch() to consume.
func (s *fakeWatchStream) pushReq(req *etcdserverpb.WatchRequest) {
	s.mu.Lock()
	s.reqQueue = append(s.reqQueue, req)
	s.mu.Unlock()

	select {
	case s.reqWaiter <- struct{}{}:
	default:
	}
}

// close signals that no more requests will come — Watch() should exit with io.EOF.
func (s *fakeWatchStream) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()

	select {
	case s.reqWaiter <- struct{}{}:
	default:
	}
}

func (s *fakeWatchStream) snapshotResps() []*etcdserverpb.WatchResponse {
	s.respMu.Lock()
	defer s.respMu.Unlock()

	out := make([]*etcdserverpb.WatchResponse, len(s.resps))
	copy(out, s.resps)

	return out
}

// fakeWatchRepo implements WatchRepo backed by in-memory data. records are in
// commit order; rev and compacted are the bounds every page reports; prev is
// the previous state of the changes, returned only when asked for.
type fakeWatchRepo struct {
	rev       int64
	compacted int64
	records   []*domain.RevisionRecord
	prev      map[domain.Revision]*domain.RevisionRecord
	listErr   error
	revErr    error // returned by CurrentRevisionValue when set

	mu        sync.Mutex
	withPrevs []bool // the withPrev flag of every ListRevisionRecords call
}

func (r *fakeWatchRepo) CurrentRevisionValue(_ context.Context) (int64, error) {
	if r.revErr != nil {
		return 0, r.revErr
	}

	return r.rev, nil
}

// ListRevisionRecords mirrors the storage contract: records after main
// revision since, up to limit, never splitting a main revision, and with
// withPrev the entries of prev for those records.
func (r *fakeWatchRepo) ListRevisionRecords(
	_ context.Context,
	since int64,
	limit int,
	withPrev bool,
) (domain.RevisionPage, error) {
	r.mu.Lock()
	r.withPrevs = append(r.withPrevs, withPrev)
	r.mu.Unlock()

	if r.listErr != nil {
		return domain.RevisionPage{}, r.listErr
	}

	page := domain.RevisionPage{Bounds: domain.RevisionBounds{Current: r.rev, Compacted: r.compacted}}

	for _, rec := range r.records {
		if rec.Rev.Main <= since {
			continue
		}

		n := len(page.Records)
		if n >= limit && (n == 0 || rec.Rev.Main != page.Records[n-1].Rev.Main) {
			break
		}

		page.Records = append(page.Records, rec)

		if p, ok := r.prev[rec.Rev]; ok && withPrev {
			if page.Prev == nil {
				page.Prev = map[domain.Revision]*domain.RevisionRecord{}
			}

			page.Prev[rec.Rev] = p
		}
	}

	return page, nil
}

// listWithPrevs returns the withPrev flag of every ListRevisionRecords call.
func (r *fakeWatchRepo) listWithPrevs() []bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]bool(nil), r.withPrevs...)
}

// fakeWatchPublisher is a controllable publisher for tests.
type fakeWatchPublisher struct {
	mu            sync.Mutex
	subscriptions []*fakeSub
	// published is what PublishedRevision reports: the highest revision
	// pushed, or set directly by publishRevision.
	published int64
}

type fakeSub struct {
	prefix    string
	namespace string
	ch        chan []domain.WatchEvent
	canceled  bool
	lagged    bool
}

func (p *fakeWatchPublisher) SubscribeBatches(
	_ context.Context,
	prefix, ns string,
) (<-chan []domain.WatchEvent, func(), func() error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	s := &fakeSub{prefix: prefix, namespace: ns, ch: make(chan []domain.WatchEvent, 64)}
	p.subscriptions = append(p.subscriptions, s)

	cleanup := func() {
		p.mu.Lock()
		defer p.mu.Unlock()

		if !s.canceled {
			s.canceled = true
			close(s.ch)
		}
	}

	errFn := func() error {
		p.mu.Lock()
		defer p.mu.Unlock()

		if s.lagged {
			return domain.ErrWatchLagged
		}

		return nil
	}

	return s.ch, cleanup, errFn
}

func (p *fakeWatchPublisher) PublishedRevision() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.published
}

// publishRevision records rev as published without delivering anything — a
// write outside every test subscription's range.
func (p *fakeWatchPublisher) publishRevision(rev int64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.published = max(p.published, rev)
}

// lag ends every open subscription the way the real publisher does when a
// subscriber's buffer is full: the channel is closed after the values already
// buffered, the subscription stops receiving pushes and stops counting as
// active, and its err func reports domain.ErrWatchLagged. The subscription
// stays recorded, so subscribeCalls still counts it.
func (p *fakeWatchPublisher) lag() {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, s := range p.subscriptions {
		if s.canceled {
			continue
		}

		s.canceled = true
		s.lagged = true
		close(s.ch)
	}
}

// push sends an event to all active subscribers as a one-event revision
// (tests assume single subscriber).
func (p *fakeWatchPublisher) push(ev domain.WatchEvent) {
	p.pushBatch(ev)
}

// pushBatch sends the events of one revision to all active subscribers as a
// single value, the way the real publisher delivers a transaction.
func (p *fakeWatchPublisher) pushBatch(events ...domain.WatchEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, s := range p.subscriptions {
		if s.canceled {
			continue
		}

		select {
		case s.ch <- events:
		default:
		}
	}

	for _, ev := range events {
		p.published = max(p.published, ev.Revision)
	}
}

func (p *fakeWatchPublisher) subscriptionCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	active := 0
	for _, s := range p.subscriptions {
		if !s.canceled {
			active++
		}
	}

	return active
}

// subscribeCalls counts every Subscribe call, cancelled subscriptions included.
func (p *fakeWatchPublisher) subscribeCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.subscriptions)
}

// -----------------------------------------------------------------------------
// Tests
// -----------------------------------------------------------------------------

// waitForResps polls until the stream has at least n responses or times out.
func waitForResps(t *testing.T, s *fakeWatchStream, n int) []*etcdserverpb.WatchResponse {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		r := s.snapshotResps()
		if len(r) >= n {
			return r
		}

		time.Sleep(5 * time.Millisecond)
	}

	t.Fatalf("timed out waiting for %d responses (got %d)", n, len(s.snapshotResps()))

	return nil
}

// awaitWatchExit blocks until the Watch goroutine feeding done returns, after
// the test has cancelled the stream's context.
func awaitWatchExit(t *testing.T, done <-chan error) {
	t.Helper()

	// Watch maps a cancelled stream to nil, so anything else is a real
	// failure. The timeout turns a hung Watch into a named failure instead
	// of a stall until the global go test deadline.
	select {
	case err := <-done:
		require.NoError(t, err, "Watch must exit cleanly after cancel")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Watch to return after cancel")
	}
}

// waitWatchResult returns what Watch returned, bounded so that a Watch which
// keeps running (e.g. a create that should have been rejected) fails the test
// promptly instead of stalling until the global go test deadline.
func waitWatchResult(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Watch to return")

		return nil
	}
}

// waitForSubscriptions blocks until the publisher holds n active
// subscriptions. createWatcher sends the Created ack before it subscribes,
// so the ack alone does not mean an event pushed now will be delivered:
// the fake publisher drops events nobody is subscribed to yet.
func waitForSubscriptions(t *testing.T, pub *fakeWatchPublisher, n int) {
	t.Helper()

	require.Eventually(t, func() bool { return pub.subscriptionCount() == n },
		time.Second, 5*time.Millisecond, "waiting for %d subscription(s)", n)
}

func TestWatchServer_Create_SendsCreatedAck(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 3}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
		},
	})

	resps := waitForResps(t, stream, 1)
	assert.True(t, resps[0].GetCreated(), "first response must be Created ack")
	assert.Equal(t, int64(0), resps[0].GetWatchId(), "first auto-assigned watch id is 0, as in etcd")
	assert.Equal(t, int64(3), resps[0].GetHeader().GetRevision())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_RealtimeEvent_Delivered(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/default/"),
				RangeEnd: []byte("/default0"),
			},
		},
	})

	// Wait for Created ack before firing an event
	waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)

	// Fire event
	pub.push(domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/foo",
		Namespace: "default",
		Revision:  5,
		Config: &domain.Config{
			Path: "/foo", Namespace: "default",
			Content: "v1", Revision: 5, CreateRevision: 5, Version: 1,
		},
	})

	resps := waitForResps(t, stream, 2)
	ev := resps[1]
	require.Len(t, ev.GetEvents(), 1)
	assert.Equal(t, mvccpb.PUT, ev.GetEvents()[0].GetType())
	assert.Equal(t, []byte("/default/foo"), ev.GetEvents()[0].GetKv().GetKey())
	assert.Equal(t, int64(5), ev.GetEvents()[0].GetKv().GetModRevision())
	assert.Equal(t, int64(5), ev.GetHeader().GetRevision(), "header carries event revision")

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_FiltersByNamespace(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	// Single-key watch
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
		},
	})

	waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)

	// Miss: wrong namespace — should NOT produce an event.
	// (Publisher's own filter will drop it since we subscribe on "default";
	// this tests the subscription filter path.)
	pub.push(domain.WatchEvent{Path: "/foo", Namespace: "other", Revision: 2})

	// Hit
	pub.push(domain.WatchEvent{
		Path: "/foo", Namespace: "default", Revision: 3,
		Config: &domain.Config{Path: "/foo", Namespace: "default", Revision: 3, Version: 1},
	})

	resps := waitForResps(t, stream, 2)
	assert.Equal(t, []byte("/default/foo"), resps[1].GetEvents()[0].GetKv().GetKey())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_FiltersByExactPathSingleKey(t *testing.T) {
	t.Parallel()

	// Single-key watch should NOT fire on sibling keys.
	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
		},
	})
	waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)

	// Push a PUT for /foo.json (prefix-matches "/foo" but NOT exact).
	// Publisher subscription is on prefix="/foo" — it will forward this event
	// to runWatcher, which must drop it via matchesEvent's exact-match check.
	pub.push(domain.WatchEvent{
		Path: "/foo.json", Namespace: "default", Revision: 2,
		Config: &domain.Config{Path: "/foo.json", Namespace: "default", Revision: 2, Version: 1},
	})

	// Now push exact match
	pub.push(domain.WatchEvent{
		Path: "/foo", Namespace: "default", Revision: 3,
		Config: &domain.Config{Path: "/foo", Namespace: "default", Revision: 3, Version: 1},
	})

	resps := waitForResps(t, stream, 2)
	require.Len(t, resps, 2, "should only receive ack + exact match")
	assert.Equal(t, []byte("/default/foo"), resps[1].GetEvents()[0].GetKv().GetKey())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_HistoricalReplay(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{
		rev: 5,
		records: []*domain.RevisionRecord{
			putRecord("default", "/foo", 2, 0, "v1", 1, 2),
			putRecord("default", "/foo", 4, 0, "v2", 2, 2),
		},
	}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key: []byte("/default/foo"), StartRevision: 1,
			},
		},
	})

	resps := waitForResps(t, stream, 3) // Created + 2 history entries

	assert.True(t, resps[0].GetCreated())
	assert.Equal(t, int64(2), resps[1].GetEvents()[0].GetKv().GetModRevision())
	assert.Equal(t, []byte("v1"), resps[1].GetEvents()[0].GetKv().GetValue())
	assert.Equal(t, int64(4), resps[2].GetEvents()[0].GetKv().GetModRevision())
	assert.Equal(t, []byte("v2"), resps[2].GetEvents()[0].GetKv().GetValue())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_HistoricalReplay_DeletesPublished(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{
		rev:     3,
		records: []*domain.RevisionRecord{deleteRecord("default", "/foo", 2, 0)},
	}
	ws := etcdv3.NewWatchServer(repo, &fakeWatchPublisher{}, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:           []byte("/default/foo"),
				StartRevision: 1,
			},
		},
	})

	resps := waitForResps(t, stream, 2)
	assert.True(t, resps[0].GetCreated())
	assert.Equal(t, mvccpb.DELETE, resps[1].GetEvents()[0].GetType())
	assert.Equal(t, int64(2), resps[1].GetEvents()[0].GetKv().GetModRevision())
	assert.Equal(t, int64(0), resps[1].GetEvents()[0].GetKv().GetVersion(), "delete version=0")

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_HistoricalDedupesWithRealtime(t *testing.T) {
	t.Parallel()

	// Verify dedup: a realtime event for a revision already sent via replay must be dropped.
	repo := &fakeWatchRepo{
		rev:     5,
		records: []*domain.RevisionRecord{putRecord("default", "/foo", 3, 0, "v1", 1, 3)},
	}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key: []byte("/default/foo"), StartRevision: 1,
			},
		},
	})

	// Wait for Created + historical event
	waitForResps(t, stream, 2)
	waitForSubscriptions(t, pub, 1)

	// Push a realtime event with rev=3 (duplicate) and rev=7 (new).
	pub.push(domain.WatchEvent{
		Path: "/foo", Namespace: "default", Revision: 3,
		Config: &domain.Config{Path: "/foo", Namespace: "default", Revision: 3, Version: 1},
	})
	pub.push(domain.WatchEvent{
		Path: "/foo", Namespace: "default", Revision: 7,
		Config: &domain.Config{Path: "/foo", Namespace: "default", Revision: 7, Version: 2},
	})

	resps := waitForResps(t, stream, 3)
	require.Len(t, resps, 3, "duplicate rev=3 must be dropped, only rev=7 delivered")
	assert.Equal(t, int64(7), resps[2].GetEvents()[0].GetKv().GetModRevision())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_Cancel_StopsWatch(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx := t.Context()

	stream := newFakeStream(ctx)
	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	// Create
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
		},
	})
	created := waitForResps(t, stream, 1)
	require.Equal(t, int64(0), created[0].GetWatchId(), "first auto-assigned watch id is 0")
	waitForSubscriptions(t, pub, 1)

	// Cancel
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CancelRequest{
			CancelRequest: &etcdserverpb.WatchCancelRequest{WatchId: 0},
		},
	})
	resps := waitForResps(t, stream, 2)
	assert.True(t, resps[1].GetCanceled(), "cancel ack sent")
	assert.Equal(t, int64(0), resps[1].GetWatchId())

	// Allow goroutine to unsubscribe
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if pub.subscriptionCount() == 0 {
			break
		}

		time.Sleep(5 * time.Millisecond)
	}
	assert.Equal(t, 0, pub.subscriptionCount(), "subscription released after cancel")

	stream.close()
	awaitWatchExit(t, done)
}

func TestWatchServer_Progress(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 9}
	ws := etcdv3.NewWatchServer(repo, &fakeWatchPublisher{}, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_ProgressRequest{
			ProgressRequest: &etcdserverpb.WatchProgressRequest{},
		},
	})

	resps := waitForResps(t, stream, 1)
	assert.Equal(t, int64(-1), resps[0].GetWatchId(), "progress response uses WatchId=-1")
	assert.Equal(t, int64(9), resps[0].GetHeader().GetRevision())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_StreamEOF_CleansUpSubscriptions(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx := t.Context()

	stream := newFakeStream(ctx)
	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
		},
	})
	waitForResps(t, stream, 1)
	assert.Equal(t, 1, pub.subscriptionCount())

	stream.close()

	err := waitWatchResult(t, done)
	require.NoError(t, err, "EOF must return nil, not an error")

	// After Watch returns, subscriptions should be released.
	assert.Equal(t, 0, pub.subscriptionCount(), "subscriptions cleaned up on stream close")
}

// TestWatchServer_CreateRejected checks that a create request the server
// refuses (undecodable key, permission denial, storage failure) cancels only
// that watch, the way etcd does: one response with WatchId -1, Created and
// Canceled set and the reason in CancelReason — while the stream stays up.
// No subscription is made and nothing is registered with the tracker.
func TestWatchServer_CreateRejected(t *testing.T) {
	t.Parallel()

	// clientv3 maps CancelReason back to rpctypes.ErrPermissionDenied only when
	// it is exactly etcd's canonical message.
	permissionDenied := status.Convert(rpctypes.ErrGRPCPermissionDenied).Message()

	tests := []struct {
		name       string
		claims     *domain.Principal
		revErr     error
		req        *etcdserverpb.WatchCreateRequest
		wantRev    int64
		wantReason string
	}{
		{
			name:       "undecodable key",
			req:        &etcdserverpb.WatchCreateRequest{Key: []byte("bad")},
			wantRev:    7,
			wantReason: `invalid watch key: "bad"`,
		},
		{
			name:       "namespace outside the token scope",
			claims:     scoped([]string{"prod"}, ""),
			req:        &etcdserverpb.WatchCreateRequest{Key: []byte("/staging/foo")},
			wantRev:    7,
			wantReason: permissionDenied,
		},
		{
			// scanAll is not bounded to any namespace.
			name:   "scanAll with a scoped token",
			claims: scoped([]string{"prod"}, ""),
			req: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/prod/"),
				RangeEnd: []byte{0},
			},
			wantRev:    7,
			wantReason: permissionDenied,
		},
		{
			name:   "cross-namespace range ending outside the scope",
			claims: scoped([]string{"a"}, ""),
			req: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/a/x"),
				RangeEnd: []byte("/z/y"),
			},
			wantRev:    7,
			wantReason: permissionDenied,
		},
		{
			// The scope covers both bounds but not the namespaces between
			// them, so only an unrestricted token may watch this range.
			name:   "cross-namespace range with both bounds in scope",
			claims: scoped([]string{"a", "z"}, ""),
			req: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/a/x"),
				RangeEnd: []byte("/z/y"),
			},
			wantRev:    7,
			wantReason: permissionDenied,
		},
		{
			// The revision cannot be read for the header either, so it is 0.
			name:       "current revision unavailable",
			revErr:     errors.New("db unavailable"),
			req:        &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
			wantRev:    0,
			wantReason: "get revision: db unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{rev: 7, revErr: tt.revErr}
			pub := &fakeWatchPublisher{}
			tr := newFakeWatchTracker()
			ws := etcdv3.NewWatchServer(repo, pub, testAuthz()).
				WithTracker(tr, func(context.Context) string { return "conn-1" })

			ctx := t.Context()
			if tt.claims != nil {
				ctx = authctx.WithPrincipal(ctx, tt.claims)
			}

			stream := newFakeStream(ctx)
			done := make(chan error, 1)
			go func() { done <- ws.Watch(stream) }()

			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{CreateRequest: tt.req},
			})
			// A progress request answered afterwards proves the stream is
			// still being served once the create has been rejected.
			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_ProgressRequest{
					ProgressRequest: &etcdserverpb.WatchProgressRequest{},
				},
			})

			resps := waitForResps(t, stream, 2)
			require.Len(t, resps, 2, "exactly one response to the rejected create, then the progress one")

			rejected := resps[0]
			assert.Equal(t, int64(-1), rejected.GetWatchId())
			assert.True(t, rejected.GetCreated())
			assert.True(t, rejected.GetCanceled())
			assert.Equal(t, tt.wantReason, rejected.GetCancelReason())
			assert.Equal(t, tt.wantRev, rejected.GetHeader().GetRevision())
			assert.Empty(t, rejected.GetEvents())

			progress := resps[1]
			assert.Equal(t, int64(-1), progress.GetWatchId())
			assert.False(t, progress.GetCreated())
			assert.False(t, progress.GetCanceled())

			select {
			case err := <-done:
				t.Fatalf("Watch returned after a rejected create: %v", err)
			default:
			}

			assert.Equal(t, 0, pub.subscribeCalls(), "a rejected create must not subscribe")
			assert.Equal(t, 0, tr.registrations(), "a rejected create must not be tracked")

			stream.close()
			awaitWatchExit(t, done)
		})
	}
}

// TestWatchServer_CreateRejected_KeepsRunningWatcher checks that rejecting a
// create request leaves a watcher already running on the same stream intact:
// it still receives live events.
func TestWatchServer_CreateRejected_KeepsRunningWatcher(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		req  *etcdserverpb.WatchCreateRequest
	}{
		{
			name: "undecodable key",
			req:  &etcdserverpb.WatchCreateRequest{Key: []byte("bad")},
		},
		{
			name: "namespace outside the token scope",
			req:  &etcdserverpb.WatchCreateRequest{Key: []byte("/staging/foo")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{rev: 0}
			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

			ctx := authctx.WithPrincipal(t.Context(), scoped([]string{"prod"}, ""))
			stream := newFakeStream(ctx)

			done := make(chan error, 1)
			go func() { done <- ws.Watch(stream) }()

			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
					CreateRequest: &etcdserverpb.WatchCreateRequest{
						Key:      []byte("/prod/"),
						RangeEnd: []byte("/prod0"),
					},
				},
			})
			waitForResps(t, stream, 1)
			waitForSubscriptions(t, pub, 1)

			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{CreateRequest: tt.req},
			})
			resps := waitForResps(t, stream, 2)
			require.True(t, resps[1].GetCanceled(), "second create must be rejected")
			assert.Equal(t, int64(-1), resps[1].GetWatchId())

			pub.push(domain.WatchEvent{
				Type: domain.EventTypeCreated, Path: "/foo", Namespace: "prod", Revision: 5,
				Config: &domain.Config{
					Path: "/foo", Namespace: "prod",
					Content: "v1", Revision: 5, CreateRevision: 5, Version: 1,
				},
			})

			resps = waitForResps(t, stream, 3)
			require.Len(t, resps, 3)
			assert.Equal(t, resps[0].GetWatchId(), resps[2].GetWatchId(), "event goes to the running watcher")
			require.Len(t, resps[2].GetEvents(), 1)
			assert.Equal(t, []byte("/prod/foo"), resps[2].GetEvents()[0].GetKv().GetKey())
			assert.Equal(t, 1, pub.subscriptionCount(), "the running watcher keeps its subscription")

			stream.close()
			awaitWatchExit(t, done)
		})
	}
}

func TestWatchServer_Create_AllowedForScanAllWithWildcardToken(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 3}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(
		authctx.WithPrincipal(context.Background(), scoped([]string{"*"}, "")),
	)
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/a/"),
				RangeEnd: []byte{0},
			},
		},
	})

	resps := waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)
	assert.True(t, resps[0].GetCreated(), "wildcard token may create a scanAll watch")

	pub.push(domain.WatchEvent{
		Type: domain.EventTypeCreated, Path: "/foo", Namespace: "anything-else", Revision: 5,
		Config: &domain.Config{
			Path: "/foo", Namespace: "anything-else",
			Content: "v1", Revision: 5, CreateRevision: 5, Version: 1,
		},
	})

	resps = waitForResps(t, stream, 2)
	require.Len(t, resps[1].GetEvents(), 1, "wildcard token receives events from any namespace under scanAll")

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_Create_AllowedForScanAllWithNilClaims(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 3}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(context.Background())
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/a/"),
				RangeEnd: []byte{0},
			},
		},
	})

	resps := waitForResps(t, stream, 1)
	assert.True(t, resps[0].GetCreated(), "auth disabled (nil claims) must allow scanAll watch creation")

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_Create_AllowedForNamespacePrefixWithScopedToken(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 3}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx, cancel := context.WithCancel(
		authctx.WithPrincipal(t.Context(), scoped([]string{"ns"}, "")),
	)
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:      []byte("/ns/"),
				RangeEnd: []byte("/ns0"),
			},
		},
	})

	resps := waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)
	assert.True(t, resps[0].GetCreated(), "a namespace prefix watch needs only that namespace")

	// A sibling namespace sharing the name prefix is outside the watched range.
	pub.push(domain.WatchEvent{
		Type: domain.EventTypeCreated, Path: "/foo", Namespace: "ns-x", Revision: 4,
		Config: &domain.Config{
			Path: "/foo", Namespace: "ns-x",
			Content: "v1", Revision: 4, CreateRevision: 4, Version: 1,
		},
	})
	pub.push(domain.WatchEvent{
		Type: domain.EventTypeCreated, Path: "/foo", Namespace: "ns", Revision: 5,
		Config: &domain.Config{
			Path: "/foo", Namespace: "ns",
			Content: "v1", Revision: 5, CreateRevision: 5, Version: 1,
		},
	})

	resps = waitForResps(t, stream, 2)
	require.Len(t, resps[1].GetEvents(), 1)
	assert.Equal(t, []byte("/ns/foo"), resps[1].GetEvents()[0].GetKv().GetKey())

	cancel()
	awaitWatchExit(t, done)
}

func TestWatchServer_MultipleWatchers_DistinctIDs(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

	ctx := t.Context()

	stream := newFakeStream(ctx)
	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/a/x")},
		},
	})
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/b/y")},
		},
	})

	resps := waitForResps(t, stream, 2)
	require.True(t, resps[0].GetCreated())
	require.True(t, resps[1].GetCreated())
	assert.Equal(t, int64(0), resps[0].GetWatchId())
	assert.Equal(t, int64(1), resps[1].GetWatchId(), "IDs are monotonic per stream")

	stream.close()
	awaitWatchExit(t, done)
}

// fakeWatchTracker counts Register/Unregister per connection ID and remembers
// the most recent registration payload for assertions.
type fakeWatchTracker struct {
	mu   sync.Mutex
	n    map[string]int
	regs int // RegisterWatch calls across all connections
	last map[string]domain.ActiveWatch
}

func newFakeWatchTracker() *fakeWatchTracker {
	return &fakeWatchTracker{n: map[string]int{}}
}

func (t *fakeWatchTracker) RegisterWatch(connID string, w domain.ActiveWatch) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n[connID]++
	t.regs++

	if t.last == nil {
		t.last = make(map[string]domain.ActiveWatch)
	}
	t.last[connID] = w
}

func (t *fakeWatchTracker) UnregisterWatch(connID string, _ int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n[connID]--
}

func (t *fakeWatchTracker) get(connID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.n[connID]
}

func (t *fakeWatchTracker) registrations() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.regs
}

type connIDKeyType struct{}

var connIDKeyForTest connIDKeyType

func TestWatchServer_Tracker_IncOnCreateDecOnCancel(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	tr := newFakeWatchTracker()
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz()).WithTracker(tr, func(ctx context.Context) string {
		v, _ := ctx.Value(connIDKeyForTest).(string)

		return v
	})

	ctx, cancel := context.WithCancel(
		context.WithValue(context.Background(), connIDKeyForTest, "conn-A"),
	)
	defer cancel()
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
		},
	})
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/bar")},
		},
	})

	// Two watches → +2.
	waitForResps(t, stream, 2)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if tr.get("conn-A") == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	assert.Equal(t, 2, tr.get("conn-A"), "Inc fires per create")

	// Cancel one (the second watch, ID 1) → -1.
	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CancelRequest{
			CancelRequest: &etcdserverpb.WatchCancelRequest{WatchId: 1},
		},
	})
	waitForResps(t, stream, 3)
	for time.Now().Before(deadline) {
		if tr.get("conn-A") == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	assert.Equal(t, 1, tr.get("conn-A"), "cancel decrements")

	// Stream closes → final defer releases the remaining watcher.
	stream.close()
	awaitWatchExit(t, done)

	for time.Now().Before(deadline) {
		if tr.get("conn-A") == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	assert.Equal(t, 0, tr.get("conn-A"), "stream EOF must dec the remaining watcher")
}

func TestWatchServer_Tracker_PassesWatchDetail(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	tr := newFakeWatchTracker()
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz()).WithTracker(tr, func(ctx context.Context) string {
		v, _ := ctx.Value(connIDKeyForTest).(string)

		return v
	})

	ctx, cancel := context.WithCancel(
		context.WithValue(context.Background(), connIDKeyForTest, "conn-X"),
	)
	defer cancel()
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{
				Key:            []byte("/default/foo"),
				RangeEnd:       []byte("/default/bar"),
				StartRevision:  42,
				PrevKv:         true,
				ProgressNotify: true,
			},
		},
	})

	waitForResps(t, stream, 1)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if tr.get("conn-X") == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	tr.mu.Lock()
	got := tr.last["conn-X"]
	tr.mu.Unlock()

	assert.Equal(t, "/default/foo", got.StartKey)
	assert.Equal(t, "/default/bar", got.EndKey)
	assert.Equal(t, int64(42), got.StartRevision)
	assert.True(t, got.PrevKv)
	assert.True(t, got.ProgressNotify)
	assert.False(t, got.CreatedAt.IsZero())
	assert.Equal(t, int64(0), got.WatchID, "first watch in stream → ID 0")

	stream.close()
	awaitWatchExit(t, done)
}

func TestWatchServer_Tracker_NoConnID_NoTracking(t *testing.T) {
	t.Parallel()

	repo := &fakeWatchRepo{rev: 0}
	pub := &fakeWatchPublisher{}
	tr := newFakeWatchTracker()
	// extractor returns "" → no tracking
	ws := etcdv3.NewWatchServer(repo, pub, testAuthz()).
		WithTracker(tr, func(context.Context) string { return "" })

	ctx := t.Context()
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/default/foo")},
		},
	})
	waitForResps(t, stream, 1)

	stream.close()
	awaitWatchExit(t, done)

	assert.Equal(t, 0, tr.get(""), "no connID → no Inc/Dec calls")
}

// A watch whose revision log cannot be read is cancelled with a reason and
// releases its subscription, rather than left open with nobody serving it;
// the stream itself keeps running for its other watches.
func TestWatchServer_ReplayError_CancelsTheWatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		startRevision int64
	}{
		{name: "start revision in the past", startRevision: 1},
		{name: "no start revision"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{rev: 5, listErr: errors.New("db unavailable")}
			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

			stream := newFakeStream(t.Context())
			done := make(chan error, 1)
			go func() { done <- ws.Watch(stream) }()

			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
					CreateRequest: &etcdserverpb.WatchCreateRequest{
						Key: []byte("/default/foo"), StartRevision: tt.startRevision,
					},
				},
			})

			resps := waitForResps(t, stream, 2)
			assert.True(t, resps[0].GetCreated())
			assert.True(t, resps[1].GetCanceled())
			assert.Equal(t, resps[0].GetWatchId(), resps[1].GetWatchId())
			assert.NotEmpty(t, resps[1].GetCancelReason())
			waitForSubscriptions(t, pub, 0)

			stream.close()
			awaitWatchExit(t, done)
		})
	}
}

// watchedEvent is the part of a delivered event the filter tests compare.
type watchedEvent struct {
	Type     mvccpb.Event_EventType
	Revision int64
}

// TestWatchServer_Filters checks that WatchCreateRequest.filters drop events
// of the filtered type on both the StartRevision replay and the live path,
// while the Created ack and progress responses are unaffected.
//
// Replay (revs 2..5) and live events (revs 6..9) interleave PUT and DELETE,
// and each case ends with an event of the type it accepts (rev 10). A leaked
// event therefore always arrives before the last expected one, so waiting for
// the expected count is enough to detect it without sleeping.
func TestWatchServer_Filters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		filters  []etcdserverpb.WatchCreateRequest_FilterType
		lastType domain.EventType
		want     []watchedEvent
	}{
		{
			name:     "no filter",
			lastType: domain.EventTypeUpdated,
			want: []watchedEvent{
				{mvccpb.PUT, 2},
				{mvccpb.DELETE, 3},
				{mvccpb.PUT, 4},
				{mvccpb.DELETE, 5},
				{mvccpb.PUT, 6},
				{mvccpb.DELETE, 7},
				{mvccpb.PUT, 8},
				{mvccpb.DELETE, 9},
				{mvccpb.PUT, 10},
			},
		},
		{
			name:     "NOPUT",
			filters:  []etcdserverpb.WatchCreateRequest_FilterType{etcdserverpb.WatchCreateRequest_NOPUT},
			lastType: domain.EventTypeDeleted,
			want: []watchedEvent{
				{mvccpb.DELETE, 3},
				{mvccpb.DELETE, 5},
				{mvccpb.DELETE, 7},
				{mvccpb.DELETE, 9},
				{mvccpb.DELETE, 10},
			},
		},
		{
			name:     "NODELETE",
			filters:  []etcdserverpb.WatchCreateRequest_FilterType{etcdserverpb.WatchCreateRequest_NODELETE},
			lastType: domain.EventTypeUpdated,
			want: []watchedEvent{
				{mvccpb.PUT, 2},
				{mvccpb.PUT, 4},
				{mvccpb.PUT, 6},
				{mvccpb.PUT, 8},
				{mvccpb.PUT, 10},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := &fakeWatchRepo{
				rev: 5,
				records: []*domain.RevisionRecord{
					putRecord("default", "/foo", 2, 0, "v", 1, 2),
					deleteRecord("default", "/foo", 3, 0),
					putRecord("default", "/foo", 4, 0, "v", 1, 4),
					deleteRecord("default", "/foo", 5, 0),
				},
			}
			pub := &fakeWatchPublisher{}
			ws := etcdv3.NewWatchServer(repo, pub, testAuthz())

			ctx, cancel := context.WithCancel(t.Context())
			stream := newFakeStream(ctx)

			done := make(chan error, 1)
			go func() { done <- ws.Watch(stream) }()

			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
					CreateRequest: &etcdserverpb.WatchCreateRequest{
						Key:           []byte("/default/"),
						RangeEnd:      []byte("/default0"),
						StartRevision: 1,
						Filters:       tt.filters,
					},
				},
			})

			waitForResps(t, stream, 1)
			waitForSubscriptions(t, pub, 1)

			live := []domain.WatchEvent{
				{Type: domain.EventTypeCreated, Revision: 6},
				{Type: domain.EventTypeDeleted, Revision: 7},
				{Type: domain.EventTypeUpdated, Revision: 8},
				{Type: domain.EventTypeDeleted, Revision: 9},
				{Type: tt.lastType, Revision: 10},
			}
			for _, ev := range live {
				ev.Namespace, ev.Path = "default", "/foo"
				pub.push(ev)
			}

			resps := waitForResps(t, stream, 1+len(tt.want))
			assert.True(t, resps[0].GetCreated(), "first response must be the Created ack")

			got := make([]watchedEvent, 0, len(resps)-1)
			for _, r := range resps[1:] {
				for _, ev := range r.GetEvents() {
					got = append(got, watchedEvent{ev.GetType(), ev.GetKv().GetModRevision()})
				}
			}
			assert.Equal(t, tt.want, got)

			// Progress responses are not events and must pass through a filter.
			stream.pushReq(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_ProgressRequest{
					ProgressRequest: &etcdserverpb.WatchProgressRequest{},
				},
			})

			resps = waitForResps(t, stream, 2+len(tt.want))
			require.Len(t, resps, 2+len(tt.want), "nothing besides the progress response may follow")
			progress := resps[len(resps)-1]
			assert.Equal(t, int64(-1), progress.GetWatchId(), "progress response uses WatchId=-1")
			assert.Equal(t, int64(5), progress.GetHeader().GetRevision())

			cancel()
			awaitWatchExit(t, done)
		})
	}
}
