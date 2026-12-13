package sessions

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/util/sliceutil"
)

// ListMine returns the caller's active (non-revoked, non-expired) sessions,
// newest first.
func (s *Service) ListMine(ctx context.Context, userID string) ([]*domain.Session, error) {
	sessions, err := s.repo.ListActiveByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("sessions: list mine: %w", err)
	}

	now := s.clock.Now()
	sessions = slices.DeleteFunc(sessions, func(sess *domain.Session) bool { return sess.IsExpired(now) })
	sortNewestFirst(sessions)

	return sessions, nil
}

// ListByUser returns all sessions (including revoked and expired) for the
// target user, newest first. Intended for admin views.
func (s *Service) ListByUser(ctx context.Context, targetID string) ([]*domain.Session, error) {
	sessions, err := s.repo.ListByUser(ctx, targetID)
	if err != nil {
		return nil, fmt.Errorf("sessions: list by user: %w", err)
	}

	sortNewestFirst(sessions)

	return sessions, nil
}

// ListEvents returns the window of audit events that match filter, newest
// first, and the number of matching events before windowing.
//
// With a UserID it reads that user's events through the user index; without
// one it scans every event. Type, From and To are applied in memory after the
// read, so the cost is proportional to the events read, not to the page.
func (s *Service) ListEvents(ctx context.Context, filter EventFilter) ([]*domain.SessionEvent, int, error) {
	events, err := s.readEvents(ctx, filter.UserID)
	if err != nil {
		return nil, 0, fmt.Errorf("sessions: list events: %w", err)
	}

	matched := make([]*domain.SessionEvent, 0, len(events))
	for _, e := range events {
		if filter.matches(e) {
			matched = append(matched, e)
		}
	}

	slices.Reverse(matched)

	return sliceutil.Paginate(matched, filter.Offset, filter.Limit), len(matched), nil
}

// readEvents returns userID's events, or every event when userID is empty,
// oldest first.
func (s *Service) readEvents(ctx context.Context, userID string) ([]*domain.SessionEvent, error) {
	if userID == "" {
		events, err := s.events.ListAll(ctx)
		if err != nil {
			return nil, fmt.Errorf("list all events: %w", err)
		}

		return events, nil
	}

	events, err := s.events.ListByUser(ctx, userID, 0, 0)
	if err != nil {
		return nil, fmt.Errorf("list user events: %w", err)
	}

	return events, nil
}

func sortNewestFirst(sessions []*domain.Session) {
	slices.SortFunc(sessions, func(a, b *domain.Session) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}

		return strings.Compare(a.ID, b.ID)
	})
}
