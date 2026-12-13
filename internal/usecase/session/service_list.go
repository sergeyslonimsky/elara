package session

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ListMine returns actor's own active sessions, newest first.
func (s *Service) ListMine(ctx context.Context, actor domain.AuthInfo) ([]*domain.Session, error) {
	if actor.UserID == "" {
		return nil, domain.ErrUnauthorized
	}

	list, err := s.sessions.ListMine(ctx, actor.UserID)
	if err != nil {
		return nil, fmt.Errorf("list own sessions: %w", err)
	}

	return list, nil
}

// ListForUser returns all of userID's sessions, including revoked and expired
// ones, newest first. For anyone but the owner it requires
// authz.Scope.RequireManageUser on userID.
//
// The authorization check and the list read one snapshot; neither writes.
func (s *Service) ListForUser(
	ctx context.Context,
	actor domain.AuthInfo,
	userID string,
) ([]*domain.Session, error) {
	list, err := storage.InReadTx(ctx, s.txm, func(ctx context.Context) ([]*domain.Session, error) {
		if err := s.authorizeTarget(ctx, actor, userID); err != nil {
			return nil, err
		}

		return s.sessions.ListByUser(ctx, userID)
	})
	if err != nil {
		return nil, fmt.Errorf("list user sessions: %w", err)
	}

	return list, nil
}
