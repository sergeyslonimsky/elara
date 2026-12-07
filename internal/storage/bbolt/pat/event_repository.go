package pat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// EventRepository is the append-only audit log of PAT lifecycle events. It
// writes the primary bucket and a by-PAT index; atomicity across them is the
// caller's responsibility.
type EventRepository struct {
	dbm bbolt.Manager
}

func NewEventRepository(dbm bbolt.Manager) *EventRepository {
	return &EventRepository{dbm: dbm}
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

	if err := q.Bucket(bucketPATEventsByPAT).Put(byOwnerKey(e.PATID, e.ID), nil); err != nil {
		return fmt.Errorf("append pat event: pat index: %w", err)
	}

	return nil
}

// ListByPAT returns every event of the PAT patID, oldest first. Index keys
// end in a random event ID, so key order says nothing about time; events with
// equal timestamps are ordered by ID to stay deterministic.
func (r *EventRepository) ListByPAT(ctx context.Context, patID string) ([]*domain.PATEvent, error) {
	q := r.dbm.GetQuerier(ctx)

	ids, err := childIDs(q.Bucket(bucketPATEventsByPAT), patID)
	if err != nil {
		return nil, fmt.Errorf("list pat events: %w", err)
	}

	events := make([]*domain.PATEvent, 0, len(ids))

	for _, id := range ids {
		m, err := bbolt.Get[internal.PATEventMeta](q, bucketPATEvents, []byte(id))
		if errors.Is(err, bbolt.ErrNotFound) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("list pat events: get %s: %w", id, err)
		}

		events = append(events, internal.PATEventMetaToDomain(m))
	}

	slices.SortFunc(events, func(a, b *domain.PATEvent) int {
		if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
			return c
		}

		return strings.Compare(a.ID, b.ID)
	})

	return events, nil
}
