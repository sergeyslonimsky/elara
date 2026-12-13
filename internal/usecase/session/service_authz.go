package session

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// authorizeTarget lets the owner act on their own sessions and anyone else
// only under authz.Scope.RequireManageUser.
func (s *Service) authorizeTarget(ctx context.Context, actor domain.AuthInfo, userID string) error {
	if actor.UserID == "" {
		return domain.ErrUnauthorized
	}

	if userID == "" {
		return domain.NewValidationError("userId", "user_id is required")
	}

	if actor.UserID == userID {
		return nil
	}

	if err := s.scope.RequireManageUser(ctx, actor.UserID, userID); err != nil {
		return fmt.Errorf("manage user sessions: %w", err)
	}

	return nil
}
