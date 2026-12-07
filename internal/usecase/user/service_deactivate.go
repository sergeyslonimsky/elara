package user

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// DeactivateResult bundles the updated user state after deactivation.
type DeactivateResult struct {
	User *domain.User
}

// Deactivate marks a user as inactive and revokes all their active sessions
// and personal access tokens. The tokens are not restored on reactivation.
// Service Tokens the user issued are not touched.
//
// All of it is performed atomically within a single transaction (EL-51
// headline invariant).
//
// Authorization: User:Write * (global) OR derived (target ∈ any group with
// Group:Write). Plus anti-escalation: caller must hold every permission
// target currently has.
func (s *Service) Deactivate(
	ctx context.Context,
	actor domain.AuthInfo,
	userID uuid.UUID,
) (*DeactivateResult, error) {
	updated, err := s.transitionStatus(
		ctx,
		actor,
		userID,
		"cannot deactivate your own account",
		s.validateLastAdmin,
		s.users.Deactivate,
		func(ctx context.Context, user *domain.User) error {
			return s.revokeCredentials(ctx, user.ID.String(), actor.UserID, "account deactivated")
		},
	)
	if err != nil {
		return nil, fmt.Errorf("deactivate user transaction: %w", err)
	}

	return &DeactivateResult{User: updated}, nil
}

// revokeCredentials revokes every session and personal access token of
// userID — the user-bound credentials — inside the caller's transaction.
// Service Tokens the user issued are deliberately left alone.
func (s *Service) revokeCredentials(ctx context.Context, userID, actorID, reason string) error {
	if err := s.sessions.RevokeAllForUser(ctx, userID, actorID, reason); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}

	if err := s.pats.RevokeAllForUser(ctx, userID, actorID, reason); err != nil {
		return fmt.Errorf("revoke personal access tokens: %w", err)
	}

	return nil
}
