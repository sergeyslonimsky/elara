package pats

import (
	"context"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Validate resolves a raw PAT secret to its PAT. It fails with an error
// wrapping domain.ErrInvalidCredential when the secret is not a PAT secret, is
// unknown, or belongs to a revoked or expired PAT.
//
// Validate does not look at the owner: a deactivated owner must be refused by
// the caller, because Casbin does not know user status.
func (s *Service) Validate(ctx context.Context, raw string) (*domain.PAT, error) {
	if !domain.IsPATSecret(raw) {
		return nil, fmt.Errorf("pats: validate: not a pat secret: %w", domain.ErrInvalidCredential)
	}

	pat, err := s.repo.GetByHash(ctx, domain.HashPATSecret(raw))
	if errors.Is(err, storage.ErrResourceNotFound) {
		return nil, fmt.Errorf("pats: validate: unknown pat: %w", domain.ErrInvalidCredential)
	}

	if err != nil {
		return nil, fmt.Errorf("pats: validate: %w", err)
	}

	if err := pat.EnsureUsable(s.clock.Now()); err != nil {
		return nil, fmt.Errorf("pats: validate %s: %w", pat.ID, err)
	}

	return pat, nil
}
