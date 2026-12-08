package txevents

import (
	"context"
	"sync"

	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Committer opens write transactions that collect notifications and publishes
// what each collected once it has committed — in commit order.
//
// The store serialises commits, but publication happens after the commit, when
// the next writer may already be running; two transactions that commit
// revisions 5 and 6 would otherwise race to publish, and a watcher that sees 6
// first drops 5 as already delivered. The Committer closes that window with one
// lock, taken by a transaction when it collects its first notification — inside
// the transaction, so while it is the only writer — and released once it has
// published. The next transaction with something to publish waits for it before
// it can commit. Taking the lock inside the transaction, never before opening
// one, keeps the order of the two locks the same for every writer.
//
// Every write path that publishes must go through the same Committer, which is
// why one is built at wiring time and shared by the usecases that write.
type Committer struct {
	txm   storage.Manager
	order sync.Mutex
}

// NewCommitter returns a Committer opening its transactions through txm.
func NewCommitter(txm storage.Manager) *Committer {
	return &Committer{txm: txm}
}

// WithTx runs fn in a write transaction with a collector in its ctx, and
// publishes what fn collected after the transaction commits. Nothing is
// published if it fails.
//
// Called inside another WithTx it only joins: the outermost call owns the
// collector, so it is the one that publishes, after its own commit.
func (c *Committer) WithTx(ctx context.Context, fn func(ctx context.Context) error) error {
	outer, pending, owner := Install(ctx)
	if !owner {
		return c.txm.WithTx(ctx, fn)
	}

	pending.order = &c.order
	defer pending.release()

	if err := c.txm.WithTx(outer, fn); err != nil {
		return err
	}

	pending.Flush(ctx)

	return nil
}
