package session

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

// EventRepository is the append-only audit log for session lifecycle events.
// It writes into three buckets (primary + two secondary indexes); atomicity
// across them is the caller's responsibility (wrap Append in Manager.WithTx
// when the partial state matters).
type EventRepository struct {
	dbm       bbolt.Manager
	bySession ownerindex.Index // a session's events
	byUser    ownerindex.Index // a user's session events
}

func NewEventRepository(dbm bbolt.Manager) *EventRepository {
	return &EventRepository{
		dbm:       dbm,
		bySession: ownerindex.Index{Bucket: bucketSessionEventsBySession},
		byUser:    ownerindex.Index{Bucket: bucketSessionEventsByUser},
	}
}

// Append validates and persists a new SessionEvent. Returns a validation error
// when the event is incomplete.
func (r *EventRepository) Append(ctx context.Context, e *domain.SessionEvent) error {
	if err := e.Validate(); err != nil {
		return fmt.Errorf("append session event: %w", err)
	}

	q := r.dbm.GetQuerier(ctx)

	if err := bbolt.Put(q, bucketSessionEvents, []byte(e.ID), internal.DomainToSessionEventMeta(e)); err != nil {
		return fmt.Errorf("append session event: %w", err)
	}

	if err := r.bySession.Add(q, e.SessionID, e.ID); err != nil {
		return fmt.Errorf("append session event: session index: %w", err)
	}

	if err := r.byUser.Add(q, e.UserID, e.ID); err != nil {
		return fmt.Errorf("append session event: user index: %w", err)
	}

	return nil
}

// ListBySession returns all events for the given sessionID, oldest first.
func (r *EventRepository) ListBySession(ctx context.Context, sessionID string) ([]*domain.SessionEvent, error) {
	events, err := r.listByOwner(ctx, r.bySession, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list session events by session: %w", err)
	}

	return events, nil
}

// ListByUser returns events for userID, oldest first, with pagination. offset
// and limit apply to that order and follow standard slice semantics (limit ≤ 0
// means return all remaining).
func (r *EventRepository) ListByUser(
	ctx context.Context,
	userID string,
	limit, offset int,
) ([]*domain.SessionEvent, error) {
	all, err := r.listByOwner(ctx, r.byUser, userID)
	if err != nil {
		return nil, fmt.Errorf("list session events by user: %w", err)
	}

	return sliceutil.Paginate(all, offset, limit), nil
}

// ListAll returns every session event, oldest first. It scans the whole
// event bucket.
func (r *EventRepository) ListAll(ctx context.Context) ([]*domain.SessionEvent, error) {
	metas, err := bbolt.List[internal.SessionEventMeta](r.dbm.GetQuerier(ctx), bucketSessionEvents)
	if err != nil {
		return nil, fmt.Errorf("list all session events: %w", err)
	}

	events := sliceutil.Map(metas, internal.SessionEventMetaToDomain)
	sortOldestFirst(events)

	return events, nil
}

// PurgeBefore deletes the events recorded before cutoff, together with their
// entries in both indexes. It examines at most limit events following the key
// after (from the first when empty) and reports how many it deleted and where
// to resume; see storage.PurgeBatch.
//
// It joins the caller's transaction, or opens one: the walk needs a cursor,
// and an event must not lose its row without its index entries.
func (r *EventRepository) PurgeBefore(
	ctx context.Context,
	cutoff time.Time,
	after string,
	limit int,
) (storage.PurgeBatch, error) {
	batch, err := storage.InTx(ctx, r.dbm, func(ctx context.Context) (storage.PurgeBatch, error) {
		q := r.dbm.GetQuerier(ctx)

		old, next, err := sweep.Step(q, bucketSessionEvents, after, limit, func(m internal.SessionEventMeta) bool {
			return m.Timestamp.Before(cutoff)
		})
		if err != nil {
			return storage.PurgeBatch{}, err
		}

		for i := range old {
			if err := r.delete(q, &old[i]); err != nil {
				return storage.PurgeBatch{}, err
			}
		}

		return storage.PurgeBatch{Deleted: len(old), Next: next}, nil
	})
	if err != nil {
		return storage.PurgeBatch{}, fmt.Errorf("purge session events: %w", err)
	}

	return batch, nil
}

// delete removes one event and its entries in both indexes.
func (r *EventRepository) delete(q bbolt.Querier, m *internal.SessionEventMeta) error {
	if err := bbolt.Delete(q, bucketSessionEvents, []byte(m.ID)); err != nil {
		return fmt.Errorf("delete session event %s: %w", m.ID, err)
	}

	if err := r.bySession.Remove(q, m.SessionID, m.ID); err != nil {
		return fmt.Errorf("delete session event %s: %w", m.ID, err)
	}

	if err := r.byUser.Remove(q, m.UserID, m.ID); err != nil {
		return fmt.Errorf("delete session event %s: %w", m.ID, err)
	}

	return nil
}

// listByOwner loads owner's events through idx and returns them oldest first.
func (r *EventRepository) listByOwner(
	ctx context.Context,
	idx ownerindex.Index,
	owner string,
) ([]*domain.SessionEvent, error) {
	metas, err := idx.Load[internal.SessionEventMeta](r.dbm.GetQuerier(ctx), owner, bucketSessionEvents)
	if err != nil {
		return nil, fmt.Errorf("scan session events: %w", err)
	}

	events := sliceutil.Map(metas, internal.SessionEventMetaToDomain)
	sortOldestFirst(events)

	return events, nil
}

// sortOldestFirst orders events by time. Keys end in a random event ID, so
// key order says nothing about time; events with equal timestamps are ordered
// by ID to stay deterministic.
func sortOldestFirst(events []*domain.SessionEvent) {
	slices.SortFunc(events, func(a, b *domain.SessionEvent) int {
		if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
			return c
		}

		return strings.Compare(a.ID, b.ID)
	})
}
