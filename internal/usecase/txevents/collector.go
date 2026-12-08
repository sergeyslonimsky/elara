// Package txevents defers notifications until the transaction that produced them
// has committed.
//
// An event must never be published before its transaction commits — a watcher
// would observe a write that a later failure rolled back, or, worse, read the
// store immediately after the notification and still see the old state, then
// wait forever for a second notification that never comes. It must also not be
// published at all if the transaction fails. Deferring is therefore not an
// optimisation; it is what makes notification consistent with the store.
//
// The collector rides in the context for the same reason the transaction handle
// does (see docs/adr/0001-usecase-owned-transactions.md): the operations that
// produce events must not care whether they run standalone or nested inside a
// larger flow. Whoever opens the outermost transaction installs the collector and
// flushes it after the commit returns; a nested call finds one installed and only
// appends. Usecases do this through a Committer, which also keeps the
// publications of concurrent transactions in commit order.
//
// It lives in its own package rather than inside a single usecase because the
// outermost transaction is not always opened by the usecase that writes: revoking
// a lease spans the lease repository and the config write path, and the lease
// usecase is the one that owns the boundary.
package txevents

import (
	"context"
	"sync"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Collector buffers notifications for one transaction.
//
// Not guarded by a mutex, deliberately. A collector belongs to a single
// transaction, and the storage backend permits one writer, so the operations
// appending to it run sequentially. Fanning out inside a transaction would break
// more than this.
type Collector struct {
	notify []func(context.Context)

	// watchEvents is the transaction's watch batch, published as one call.
	watchEvents []domain.WatchEvent
	// stateBefore holds, for each key the batch changes, the PrevKV of its
	// first event: the key as it was before the transaction.
	stateBefore map[domain.KeyRef]*domain.KVPair

	// order is the publication lock of the Committer that owns this collector,
	// nil for one installed outside a Committer. held says this collector
	// holds it: taken with the first notification, released after the flush.
	order *sync.Mutex
	held  bool
}

type collectorKey struct{}

// Install returns a ctx carrying a collector, the collector itself, and whether
// this caller is the one that installed it.
//
// Only the installer may flush. That is what makes an operation behave the same
// way standalone and nested: called on its own, a write installs the collector
// and publishes after its own commit; called from inside a larger transaction, it
// finds the outer collector and leaves publication to the boundary that owns it.
func Install(ctx context.Context) (context.Context, *Collector, bool) {
	if existing, ok := ctx.Value(collectorKey{}).(*Collector); ok {
		return ctx, existing, false
	}

	c := &Collector{}

	return context.WithValue(ctx, collectorKey{}, c), c, true
}

// Add buffers fn in the collector ctx carries, to run after the transaction
// commits. Without one — a caller outside any Committer transaction — fn runs
// at once, since there is no commit left to wait for.
func Add(ctx context.Context, fn func(context.Context)) {
	if c, ok := ctx.Value(collectorKey{}).(*Collector); ok {
		c.Add(fn)

		return
	}

	fn(ctx)
}

// AddWatchEvent is Collector.AddWatchEvent on the collector ctx carries. Without
// one the event is published at once, as Add does.
func AddWatchEvent(ctx context.Context, publish func(context.Context, []domain.WatchEvent), ev domain.WatchEvent) {
	if c, ok := ctx.Value(collectorKey{}).(*Collector); ok {
		c.AddWatchEvent(publish, ev)

		return
	}

	publish(ctx, []domain.WatchEvent{ev})
}

// Add buffers a notification.
func (c *Collector) Add(fn func(context.Context)) {
	c.acquire()
	c.notify = append(c.notify, fn)
}

// AddWatchEvent buffers a watch event for this transaction's batch.
//
// Every write of a transaction shares one revision, and a watcher must receive
// that revision as one unit, as etcd delivers it in one WatchResponse. The
// events are therefore not published one by one: all events added during the
// transaction go to publish in a single call, in the order they were added,
// at the point of the flush where the first of them was added. publish must
// be the same for every event of a transaction; only the first one is kept.
//
// A key changed more than once in the transaction has its later events carry
// the key's state before the transaction as PrevKV, not the state the previous
// change left: PrevKV is the key as it was before the event's revision, which
// all its changes share — as etcd reads it, and as a replay from the revision
// records reports it. An event that creates the key carries none.
func (c *Collector) AddWatchEvent(publish func(context.Context, []domain.WatchEvent), ev domain.WatchEvent) {
	if len(c.watchEvents) == 0 {
		c.acquire()
		c.stateBefore = make(map[domain.KeyRef]*domain.KVPair)
		c.notify = append(c.notify, func(ctx context.Context) {
			events := c.watchEvents
			c.watchEvents = nil
			c.stateBefore = nil
			publish(ctx, events)
		})
	}

	ref := domain.KeyRef{Namespace: ev.Namespace, Path: ev.Path}
	if before, seen := c.stateBefore[ref]; seen {
		if ev.Type != domain.EventTypeCreated {
			ev.PrevKV = before
		}
	} else {
		c.stateBefore[ref] = ev.PrevKV
	}

	c.watchEvents = append(c.watchEvents, ev)
}

// Flush publishes everything buffered, in the order it was produced.
//
// The ctx passed here must NOT be the one from inside the transaction: that one
// carries a handle to a transaction that is already over, and a repository call
// made with it would join something finished. Callers pass the ctx they held
// before opening the boundary.
func (c *Collector) Flush(ctx context.Context) {
	defer c.release()

	for _, fn := range c.notify {
		fn(ctx)
	}

	c.notify = nil
}

// acquire takes the owning Committer's publication lock on the first
// notification. It runs inside the transaction, so a later transaction can
// only take the lock after this one has published.
func (c *Collector) acquire() {
	if c.order == nil || c.held {
		return
	}

	c.order.Lock()
	c.held = true
}

// release gives the publication lock back, after a flush or when the
// transaction failed and nothing will be published. Safe to call repeatedly.
func (c *Collector) release() {
	if !c.held {
		return
	}

	c.notify = nil
	c.watchEvents = nil
	c.stateBefore = nil
	c.held = false
	c.order.Unlock()
}
