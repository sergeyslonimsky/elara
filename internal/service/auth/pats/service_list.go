package pats

import (
	"context"
	"fmt"
	"slices"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Get returns the PAT id, revoked or not.
func (s *Service) Get(ctx context.Context, id string) (*domain.PAT, error) {
	pat, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("pats: get: %w", err)
	}

	return pat, nil
}

// ListByUser returns userID's PATs that have not been revoked, expired ones
// included, newest first.
func (s *Service) ListByUser(ctx context.Context, userID string) ([]*domain.PAT, error) {
	all, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("pats: list: %w", err)
	}

	out := slices.DeleteFunc(all, (*domain.PAT).IsRevoked)

	slices.SortStableFunc(out, func(a, b *domain.PAT) int {
		return b.CreatedAt.Compare(a.CreatedAt)
	})

	return out, nil
}
