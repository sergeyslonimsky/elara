package user

import (
	"context"
	"fmt"
)

// revokeCredentials revokes every session and personal access token of
// userID — the user-bound credentials — inside the caller's transaction. It
// backs Deactivate, Delete and an admin's ResetPassword. Service Tokens the
// user issued are deliberately left alone.
func (s *Service) revokeCredentials(ctx context.Context, userID, actorID, reason string) error {
	if err := s.sessions.RevokeAllForUser(ctx, userID, actorID, reason); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}

	if err := s.pats.RevokeAllForUser(ctx, userID, actorID, reason); err != nil {
		return fmt.Errorf("revoke personal access tokens: %w", err)
	}

	return nil
}
