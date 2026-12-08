package pat

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/ownerindex"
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
