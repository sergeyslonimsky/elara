package config

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// revisionAllocatorKey is the transaction-scoped key of the allocator.
type revisionAllocatorKey struct{}

// revisionAllocator hands out the revisions of one write transaction.
//
// etcd commits a transaction at one revision, however many keys it writes, and
// orders the changes within it by sub-revision. The allocator reproduces that:
// the first write of a transaction advances the stored counter, every later
// write reuses the result and takes the next sub-revision. It lives exactly as
// long as the transaction (bbolt.TxValue), so a rollback, which also discards
// the counter's advance, discards the allocator with it.
type revisionAllocator struct {
	main    int64
	nextSub int64
}

// allocateRevision returns the revision of the next change made by the
// transaction in ctx. q must be that transaction's Querier.
func allocateRevision(ctx context.Context, q bbolt.Querier) (domain.Revision, error) {
	alloc, ok := bbolt.TxValue(ctx, revisionAllocatorKey{}, func() *revisionAllocator {
		return &revisionAllocator{}
	})
	if !ok {
		// No transaction to share: q opens its own per operation, so this
		// change is a revision of its own.
		alloc = &revisionAllocator{}
	}

	if alloc.main == 0 {
		main, err := advanceRevision(q)
		if err != nil {
			return domain.Revision{}, err
		}

		alloc.main = main
	}

	rev := domain.Revision{Main: alloc.main, Sub: alloc.nextSub}
	alloc.nextSub++

	return rev, nil
}

// advanceRevision increments the stored main revision and returns the new one.
func advanceRevision(q bbolt.Querier) (int64, error) {
	sys := q.Bucket(bucketSys)
	next := keyenc.ParseRevision(sys.Get([]byte(sysRevisionKeyName))) + 1

	if err := sys.Put([]byte(sysRevisionKeyName), keyenc.RevisionBytes(next)); err != nil {
		return 0, fmt.Errorf("update revision: %w", err)
	}

	return next, nil
}
