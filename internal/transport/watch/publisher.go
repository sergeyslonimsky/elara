package watch

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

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
}

type Publisher struct {
	subscriptions map[string]*subscription
	mu            sync.RWMutex
	nextID        int
}

func NewPublisher() *Publisher {
	return &Publisher{
		subscriptions: make(map[string]*subscription),
	}
}

// Subscribe registers a new subscription filtered by pathPrefix+namespace and
// returns an event channel and an idempotent cleanup function.
//
// Lifecycle contract:
//   - The caller MUST invoke cleanup() when done, typically via defer. Failing
//     to do so leaks the subscription (channel + map entry) until Publisher
//     shutdown.
//   - ctx is NOT used to auto-cancel the subscription. The cleanup function is
//     the only way to release resources. The ctx parameter is preserved for
//     future use and for compatibility with cancellable callers.
//   - The returned channel is closed by cleanup() (or by Shutdown()). Readers
//     must handle a closed channel.
//   - cleanup() is safe to call multiple times (sync.Once-guarded).
func (p *Publisher) Subscribe(
	_ context.Context,
	pathPrefix, namespace string,
) (<-chan domain.WatchEvent, func()) {
	sub := &subscription{
		pathPrefix: pathPrefix,
		namespace:  namespace,
		events:     make(chan domain.WatchEvent, defaultBufferSize),
	}

	return sub.events, p.register(sub)
}

// SubscribeBatches is Subscribe for consumers that must see a revision as one
// unit: each value received holds the matching events of one revision, in the
// order they were made. A revision with no matching event is not delivered. The
// lifecycle contract is Subscribe's.
func (p *Publisher) SubscribeBatches(
	_ context.Context,
	pathPrefix, namespace string,
) (<-chan []domain.WatchEvent, func()) {
	sub := &subscription{
		pathPrefix: pathPrefix,
		namespace:  namespace,
		batches:    make(chan []domain.WatchEvent, defaultBufferSize),
	}

	return sub.batches, p.register(sub)
}

func (p *Publisher) NotifyCreated(_ context.Context, cfg *domain.Config) {
	p.notify(domain.NewConfigWatchEvent(domain.EventTypeCreated, cfg))
}

func (p *Publisher) NotifyUpdated(_ context.Context, cfg *domain.Config) {
	p.notify(domain.NewConfigWatchEvent(domain.EventTypeUpdated, cfg))
}

func (p *Publisher) NotifyDeleted(_ context.Context, path, namespace string, revision int64) {
	p.notify(domain.NewDeleteWatchEvent(path, namespace, revision))
}

// NotifyBatch publishes the events of one transaction. Subscribe consumers get
// them one by one; SubscribeBatches consumers get each revision's matching
// events as one value.
func (p *Publisher) NotifyBatch(_ context.Context, events []domain.WatchEvent) {
	p.publish(events)
}

func (p *Publisher) NotifyConfigLocked(_ context.Context, cfg *domain.Config) {
	p.notify(domain.NewConfigWatchEvent(domain.EventTypeLocked, cfg))
}

func (p *Publisher) NotifyConfigUnlocked(_ context.Context, cfg *domain.Config) {
	p.notify(domain.NewConfigWatchEvent(domain.EventTypeUnlocked, cfg))
}

func (p *Publisher) NotifyNamespaceLocked(_ context.Context, namespace string) {
	p.notify(domain.WatchEvent{
		Type:      domain.EventTypeNamespaceLocked,
		Namespace: namespace,
		Timestamp: time.Now(),
	})
}

func (p *Publisher) NotifyNamespaceUnlocked(_ context.Context, namespace string) {
	p.notify(domain.WatchEvent{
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

func (p *Publisher) notify(event domain.WatchEvent) {
	p.publish([]domain.WatchEvent{event})
}

func (p *Publisher) publish(events []domain.WatchEvent) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	for _, sub := range p.subscriptions {
		if sub.batches != nil {
			deliverBatches(sub, events)

			continue
		}

		for _, event := range events {
			if !matches(sub, event) {
				continue
			}

			select {
			case sub.events <- event:
			default:
				logDropped(event)
			}
		}
	}
}

// deliverBatches sends sub one value per revision in events, holding that
// revision's matching events. Runs of equal revision are split rather than
// assumed, so a caller handing over several revisions at once still produces
// one value each.
func deliverBatches(sub *subscription, events []domain.WatchEvent) {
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
			for _, event := range batch {
				logDropped(event)
			}
		}
	}
}

func logDropped(event domain.WatchEvent) {
	slog.Warn("watch event dropped: subscriber buffer full",
		"path", event.Path,
		"namespace", event.Namespace,
		"type", event.Type.String(),
	)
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
