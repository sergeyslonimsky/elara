package session

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ListEvents returns a page of the session audit log, newest first.
//
// Authorization: with in.UserID, the rule for that user's sessions
// (the owner, or authz.Scope.RequireManageUser); without, User:Write on the
// global domain, since the log then covers every user.
func (s *Service) ListEvents(
	ctx context.Context,
	actor domain.AuthInfo,
	in ListEventsInput,
) (*domain.Page[*domain.SessionEvent], error) {
	if !in.From.IsZero() && !in.To.IsZero() && !in.From.Before(in.To) {
		return nil, domain.NewValidationError("to", "to must be after from")
	}

	page := in.WithDefaults()

	result, err := storage.InReadTx(ctx, s.txm, func(ctx context.Context) (*domain.Page[*domain.SessionEvent], error) {
		if err := s.authorizeEvents(ctx, actor, in.UserID); err != nil {
			return nil, err
		}

		events, total, err := s.sessions.ListEvents(ctx, sessions.EventFilter{
			UserID: in.UserID,
			Type:   in.Type,
			From:   in.From,
			To:     in.To,
			Limit:  page.Limit,
			Offset: page.Offset,
		})
		if err != nil {
			return nil, fmt.Errorf("list events: %w", err)
		}

		return &domain.Page[*domain.SessionEvent]{
			Items:  events,
			Total:  total,
			Limit:  page.Limit,
			Offset: page.Offset,
		}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list session events: %w", err)
	}

	return result, nil
}

func (s *Service) authorizeEvents(ctx context.Context, actor domain.AuthInfo, userID string) error {
	if userID != "" {
		return s.authorizeTarget(ctx, actor, userID)
	}

	if actor.UserID == "" {
		return domain.ErrUnauthorized
	}

	if !s.pdp.HasGlobal(actor.UserID, domain.ObjectUser, domain.ActionWrite) {
		return domain.ErrForbidden
	}

	return nil
}
