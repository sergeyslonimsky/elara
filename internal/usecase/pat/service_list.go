package pat

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ListMine returns actor's own PATs that are not revoked, newest first.
func (s *Service) ListMine(ctx context.Context, actor domain.AuthInfo) ([]*domain.PAT, error) {
	if actor.UserID == "" {
		return nil, domain.ErrUnauthorized
	}

	list, err := s.pats.ListByUser(ctx, actor.UserID)
	if err != nil {
		return nil, fmt.Errorf("list own pats: %w", err)
	}

	return list, nil
}

// ListForUser returns userID's PATs that are not revoked. For anyone but the
// owner it requires authz.Scope.RequireManageUser on userID.
//
// The authorization check and the list read one snapshot; neither writes.
func (s *Service) ListForUser(
	ctx context.Context,
	actor domain.AuthInfo,
	userID string,
) ([]*domain.PAT, error) {
	list, err := storage.InReadTx(ctx, s.txm, func(ctx context.Context) ([]*domain.PAT, error) {
		if err := s.authorizeTarget(ctx, actor, userID); err != nil {
			return nil, err
		}

		return s.pats.ListByUser(ctx, userID)
	})
	if err != nil {
		return nil, fmt.Errorf("list user pats: %w", err)
	}

	return list, nil
}
