package watch

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

const defaultBufferSize = 100

// subscription receives either single events (events) or whole revisions
// (batches); exactly one of the two channels is set.
type subscription struct {
	pathPrefix string
	namespace  string
	events     chan domain.WatchEvent
	batches    chan []domain.WatchEvent

	// lagged is set when the publisher ended the subscription because the
	// next value did not fit its buffer.
	lagged atomic.Bool
}

// Publisher fans watch events out to its subscribers.
//
// It never drops an event for a slow subscriber and carries on: a subscriber
// that misses one event and keeps receiving the later ones cannot tell, and
// stays out of sync for good. A subscriber whose buffer is full when the next
// value arrives is ended instead — its channel is closed after everything
// already in it, and its err reports domain.ErrWatchLagged — so it knows that
// every value before the close arrived and that it has to catch up.
type Publisher struct {
	subscriptions map[string]*subscription
	mu            sync.Mutex
	nextID        int
	lagged        metric.Int64Counter

	// published is the highest revision handed to the subscribers so far.
	// Stored after the events are in every subscriber's buffer, so a reader
	// that loads it and then drains its own channel has seen every event of
	// its subscription up to that revision.
	published atomic.Int64
}

func NewPublisher() *Publisher {
	lagged, err := otel.GetMeterProvider().Meter("elara/watch").Int64Counter(
		"elara_watch_subscribers_lagged_total",
		metric.WithDescription("Watch subscriptions ended because the subscriber fell behind."),
	)
	if err != nil {
		slog.Warn("failed to register elara_watch_subscribers_lagged_total counter", "err", err)
	}

	return &Publisher{
		subscriptions: make(map[string]*subscription),
		lagged:        lagged,
	}
}

// Subscribe registers a new subscription filtered by pathPrefix+namespace and
// returns an event channel, an idempotent cleanup function, and err, which
// tells why the channel was closed.
//
// Lifecycle contract:
//   - The caller MUST invoke cleanup() when done, typically via defer. Failing
//     to do so leaks the subscription (channel + map entry) until Publisher
//     shutdown.
//   - ctx is NOT used to auto-cancel the subscription. The cleanup function is
//     the only way to release resources. The ctx parameter is preserved for
//     future use and for compatibility with cancellable callers.
//   - The returned channel is closed by cleanup(), by Shutdown(), or by the
//     publisher when the subscriber fell behind. Readers must handle a closed
//     channel; once it is closed, err() returns domain.ErrWatchLagged in the
//     last case and nil otherwise.
//   - cleanup() is safe to call multiple times (sync.Once-guarded).
func (p *Publisher) Subscribe(
	_ context.Context,
	pathPrefix, namespace string,
) (<-chan domain.WatchEvent, func(), func() error) {
	sub := &subscription{
		pathPrefix: pathPrefix,
		namespace:  namespace,
		events:     make(chan domain.WatchEvent, defaultBufferSize),
	}

	return sub.events, p.register(sub), sub.err
}

// SubscribeBatches is Subscribe for consumers that must see a revision as one
// unit: each value received holds the matching events of one revision, in the
// order they were made. A revision with no matching event is not delivered. The
// lifecycle contract is Subscribe's.
func (p *Publisher) SubscribeBatches(
	_ context.Context,
	pathPrefix, namespace string,
) (<-chan []domain.WatchEvent, func(), func() error) {
	sub := &subscription{
		pathPrefix: pathPrefix,
		namespace:  namespace,
		batches:    make(chan []domain.WatchEvent, defaultBufferSize),
	}

	return sub.batches, p.register(sub), sub.err
}

func (p *Publisher) NotifyCreated(ctx context.Context, cfg *domain.Config) {
	p.notify(ctx, domain.NewConfigWatchEvent(domain.EventTypeCreated, cfg))
}

// PublishedRevision is the highest revision whose events have been delivered
// to every subscriber's buffer (or ended the subscriptions that could not take
// them). Events are published in revision order, so every event at or below it
// is already in the buffers — what a watch needs before it may report that
// revision as progress.
func (p *Publisher) PublishedRevision() int64 {
	return p.published.Load()
}

func (p *Publisher) NotifyUpdated(ctx context.Context, cfg *domain.Config) {
	p.notify(ctx, domain.NewConfigWatchEvent(domain.EventTypeUpdated, cfg))
}

func (p *Publisher) NotifyDeleted(ctx context.Context, path, namespace string, revision int64) {
	p.notify(ctx, domain.NewDeleteWatchEvent(path, namespace, revision))
}

// NotifyBatch publishes the events of one transaction. Subscribe consumers get
// them one by one; SubscribeBatches consumers get each revision's matching
// events as one value.
func (p *Publisher) NotifyBatch(ctx context.Context, events []domain.WatchEvent) {
	p.publish(ctx, events)
}

func (p *Publisher) NotifyConfigLocked(ctx context.Context, cfg *domain.Config) {
	p.notify(ctx, domain.NewConfigWatchEvent(domain.EventTypeLocked, cfg))
}

func (p *Publisher) NotifyConfigUnlocked(ctx context.Context, cfg *domain.Config) {
	p.notify(ctx, domain.NewConfigWatchEvent(domain.EventTypeUnlocked, cfg))
}

func (p *Publisher) NotifyNamespaceLocked(ctx context.Context, namespace string) {
	p.notify(ctx, domain.WatchEvent{
		Type:      domain.EventTypeNamespaceLocked,
		Namespace: namespace,
		Timestamp: time.Now(),
	})
}

func (p *Publisher) NotifyNamespaceUnlocked(ctx context.Context, namespace string) {
	p.notify(ctx, domain.WatchEvent{
		Type:      domain.EventTypeNamespaceUnlocked,
		Namespace: namespace,
		Timestamp: time.Now(),
	})
}

// Shutdown closes every active subscription channel. Implements
// lifecycle.Resource. The provided context is unused — cleanup is synchronous
// and local.
func (p *Publisher) Shutdown(_ context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	for id, sub := range p.subscriptions {
		sub.close()
		delete(p.subscriptions, id)
	}

	return nil
}

// register adds sub and returns its idempotent cleanup.
func (p *Publisher) register(sub *subscription) func() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.nextID++
	id := strconv.Itoa(p.nextID)
	p.subscriptions[id] = sub

	var cleanupOnce sync.Once

	return func() {
		cleanupOnce.Do(func() {
			p.mu.Lock()
			defer p.mu.Unlock()

			if s, ok := p.subscriptions[id]; ok {
				s.close()
				delete(p.subscriptions, id)
			}
		})
	}
}

func (p *Publisher) notify(ctx context.Context, event domain.WatchEvent) {
	p.publish(ctx, []domain.WatchEvent{event})
}

// publish delivers events to every subscriber, ending the ones that cannot
// take them.
//
// Holds the write lock, not a read lock, although it only sends: ending a
// subscriber closes its channel, which must not race with another publish
// sending to it — and if two publishes ran side by side, the later one could
// still deliver its event after the earlier one had found the buffer full,
// handing the subscriber an event that follows the one it missed. Every send
// is non-blocking, so holding the lock costs little.
func (p *Publisher) publish(ctx context.Context, events []domain.WatchEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for id, sub := range p.subscriptions {
		deliver := deliverEvents
		if sub.batches != nil {
			deliver = deliverBatches
		}

		if !deliver(sub, events) {
			p.endLagged(ctx, id, sub)
		}
	}

	for _, event := range events {
		if event.Revision > p.published.Load() {
			p.published.Store(event.Revision)
		}
	}
}

// endLagged ends sub, whose buffer could not take the next value. Called with
// p.mu held.
func (p *Publisher) endLagged(ctx context.Context, id string, sub *subscription) {
	sub.lagged.Store(true)
	sub.close()
	delete(p.subscriptions, id)

	kind := "events"
	if sub.batches != nil {
		kind = "batches"
	}

	slog.WarnContext(ctx, "watch subscriber fell behind; subscription ended",
		"kind", kind,
		"namespace", sub.namespace,
		"path_prefix", sub.pathPrefix,
	)

	if p.lagged != nil {
		p.lagged.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", kind)))
	}
}

// deliverEvents sends sub each matching event, and reports false at the first
// one its buffer cannot take.
func deliverEvents(sub *subscription, events []domain.WatchEvent) bool {
	for _, event := range events {
		if !matches(sub, event) {
			continue
		}

		select {
		case sub.events <- event:
		default:
			return false
		}
	}

	return true
}

// deliverBatches sends sub one value per revision in events, holding that
// revision's matching events. Runs of equal revision are split rather than
// assumed, so a caller handing over several revisions at once still produces
// one value each. Reports false at the first value its buffer cannot take.
func deliverBatches(sub *subscription, events []domain.WatchEvent) bool {
	for start := 0; start < len(events); {
		end := start + 1
		for end < len(events) && events[end].Revision == events[start].Revision {
			end++
		}

		var batch []domain.WatchEvent

		for _, event := range events[start:end] {
			if matches(sub, event) {
				batch = append(batch, event)
			}
		}

		start = end

		if len(batch) == 0 {
			continue
		}

		select {
		case sub.batches <- batch:
		default:
			return false
		}
	}

	return true
}

// err reports why the subscription's channel was closed; see Subscribe.
func (s *subscription) err() error {
	if s.lagged.Load() {
		return domain.ErrWatchLagged
	}

	return nil
}

func (s *subscription) close() {
	if s.batches != nil {
		close(s.batches)

		return
	}

	close(s.events)
}

func matches(sub *subscription, event domain.WatchEvent) bool {
	if sub.namespace != "" && sub.namespace != event.Namespace {
		return false
	}

	// Namespace-level events (path=="") are delivered to every subscriber of
	// that namespace regardless of pathPrefix — a namespace lock affects all
	// configs beneath any prefix.
	if event.Path == "" {
		return true
	}

	if sub.pathPrefix != "" && !strings.HasPrefix(event.Path, sub.pathPrefix) {
		return false
	}

	return true
}
