package pat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/ownerindex"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/sweep"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/internal/util/sliceutil"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// EventRepository is the append-only audit log of PAT lifecycle events. It
// writes the primary bucket and a by-PAT index; atomicity across them is the
// caller's responsibility.
type EventRepository struct {
	dbm   bbolt.Manager
	byPAT ownerindex.Index // a PAT's events
}

func NewEventRepository(dbm bbolt.Manager) *EventRepository {
	return &EventRepository{dbm: dbm, byPAT: ownerindex.Index{Bucket: bucketPATEventsByPAT}}
}

// Append validates and persists a new PATEvent.
func (r *EventRepository) Append(ctx context.Context, e *domain.PATEvent) error {
	if err := e.Validate(); err != nil {
		return fmt.Errorf("append pat event: %w", err)
	}

	q := r.dbm.GetQuerier(ctx)

	if err := bbolt.Put(q, bucketPATEvents, []byte(e.ID), internal.DomainToPATEventMeta(e)); err != nil {
		return fmt.Errorf("append pat event: %w", err)
	}

	if err := r.byPAT.Add(q, e.PATID, e.ID); err != nil {
		return fmt.Errorf("append pat event: pat index: %w", err)
	}

	return nil
}

// ListByPAT returns every event of the PAT patID, oldest first. Index keys
// end in a random event ID, so key order says nothing about time; events with
// equal timestamps are ordered by ID to stay deterministic.
func (r *EventRepository) ListByPAT(ctx context.Context, patID string) ([]*domain.PATEvent, error) {
	metas, err := r.byPAT.Load[internal.PATEventMeta](r.dbm.GetQuerier(ctx), patID, bucketPATEvents)
	if err != nil {
		return nil, fmt.Errorf("list pat events: %w", err)
	}

	events := sliceutil.Map(metas, internal.PATEventMetaToDomain)

	slices.SortFunc(events, func(a, b *domain.PATEvent) int {
		if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
			return c
		}

		return strings.Compare(a.ID, b.ID)
	})

	return events, nil
}

// PurgeBefore deletes the events recorded before cutoff, together with their
// by-PAT index entries. It examines at most limit events following the key
// after (from the first when empty) and reports how many it deleted and where
// to resume; see storage.PurgeBatch.
//
// It joins the caller's transaction, or opens one: the walk needs a cursor,
// and an event must not lose its row without its index entry.
func (r *EventRepository) PurgeBefore(
	ctx context.Context,
	cutoff time.Time,
	after string,
	limit int,
) (storage.PurgeBatch, error) {
	batch, err := storage.InTx(ctx, r.dbm, func(ctx context.Context) (storage.PurgeBatch, error) {
		q := r.dbm.GetQuerier(ctx)

		old, next, err := sweep.Step(q, bucketPATEvents, after, limit, func(m internal.PATEventMeta) bool {
			return m.Timestamp.Before(cutoff)
		})
		if err != nil {
			return storage.PurgeBatch{}, err
		}

		for i := range old {
			m := &old[i]

			if err := bbolt.Delete(q, bucketPATEvents, []byte(m.ID)); err != nil {
				return storage.PurgeBatch{}, fmt.Errorf("delete pat event %s: %w", m.ID, err)
			}

			if err := r.byPAT.Remove(q, m.PATID, m.ID); err != nil {
				return storage.PurgeBatch{}, fmt.Errorf("delete pat event %s: %w", m.ID, err)
			}
		}

		return storage.PurgeBatch{Deleted: len(old), Next: next}, nil
	})
	if err != nil {
		return storage.PurgeBatch{}, fmt.Errorf("purge pat events: %w", err)
	}

	return batch, nil
}
