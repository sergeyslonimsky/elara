package pats

import (
	"context"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// newEvent builds and validates one audit event for pat. Callers build the
// event before they write the PAT, so an invalid event fails the operation
// before anything is persisted, even outside a transaction.
func newEvent(
	pat *domain.PAT,
	eventType domain.PATEventType,
	actorID, reason, ip string,
	at time.Time,
) (*domain.PATEvent, error) {
	id, err := domain.NewEventID()
	if err != nil {
		return nil, fmt.Errorf("generate event id: %w", err)
	}

	event := &domain.PATEvent{
		ID:        id,
		PATID:     pat.ID,
		UserID:    pat.UserID,
		Type:      eventType,
		ActorID:   actorID,
		Reason:    reason,
		IP:        ip,
		Timestamp: at,
	}

	if err := event.Validate(); err != nil {
		return nil, fmt.Errorf("build pat event: %w", err)
	}

	return event, nil
}

// appendEvent persists an event built by newEvent.
func (s *Service) appendEvent(ctx context.Context, event *domain.PATEvent) error {
	if err := s.events.Append(ctx, event); err != nil {
		return fmt.Errorf("append %s event: %w", event.Type, err)
	}

	return nil
}
