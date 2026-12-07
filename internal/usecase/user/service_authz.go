package user

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// authorizeManageUser is the authorization shared by ResetPassword, Delete
// and the status transitions: authz.Scope.RequireManageUser — scope (User:
// Write * or Group:Write on one of target's groups) plus anti-escalation, so
// a password reset cannot enable impersonation that elevates the actor
// beyond their own boundary.
func (s *Service) authorizeManageUser(
	ctx context.Context,
	actor domain.AuthInfo,
	targetID string,
) error {
	if err := s.scope.RequireManageUser(ctx, actor.UserID, targetID); err != nil {
		return fmt.Errorf("require manage user: %w", err)
	}

	return nil
}
