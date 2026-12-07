package pats

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Revoke terminates the PAT id and appends an event of params.Type. Revoking
// an already revoked PAT changes nothing and records nothing.
func (s *Service) Revoke(ctx context.Context, id string, params RevokeParams) error {
	pat, err := s.repo.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("pats: revoke: %w", err)
	}

	if err := s.revoke(ctx, pat, params); err != nil {
		return fmt.Errorf("pats: revoke: %w", err)
	}

	return nil
}

// RevokeAllForUser revokes every PAT of userID that is not revoked yet and
// appends a RevokedCascade event for each. Atomicity is the caller's.
func (s *Service) RevokeAllForUser(ctx context.Context, userID, actorID, reason string) error {
	all, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("pats: revoke all: %w", err)
	}

	params := RevokeParams{ActorID: actorID, Reason: reason, Type: domain.PATEventRevokedCascade}

	for _, pat := range all {
		if err := s.revoke(ctx, pat, params); err != nil {
			return fmt.Errorf("pats: revoke all: %w", err)
		}
	}

	return nil
}

func (s *Service) revoke(ctx context.Context, pat *domain.PAT, params RevokeParams) error {
	if pat.IsRevoked() {
		return nil
	}

	now := s.clock.Now()

	event, err := newEvent(pat, params.Type, params.ActorID, params.Reason, "", now)
	if err != nil {
		return err
	}

	pat.RevokedAt = &now
	pat.RevokedBy = params.ActorID

	if err := s.repo.Update(ctx, pat); err != nil {
		return fmt.Errorf("update pat %s: %w", pat.ID, err)
	}

	return s.appendEvent(ctx, event)
}
