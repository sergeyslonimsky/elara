package pats

import (
	"context"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// appendEvent records one audit event for pat.
func (s *Service) appendEvent(
	ctx context.Context,
	pat *domain.PAT,
	eventType domain.PATEventType,
	actorID, reason, ip string,
	at time.Time,
) error {
	id, err := domain.NewEventID()
	if err != nil {
		return fmt.Errorf("generate event id: %w", err)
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

	if err := s.events.Append(ctx, event); err != nil {
		return fmt.Errorf("append %s event: %w", eventType, err)
	}

	return nil
}
