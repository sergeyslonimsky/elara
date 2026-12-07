package pat

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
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
func (s *Service) ListForUser(
	ctx context.Context,
	actor domain.AuthInfo,
	userID string,
) ([]*domain.PAT, error) {
	var list []*domain.PAT

	err := s.txm.WithTx(ctx, func(ctx context.Context) error {
		if err := s.authorizeTarget(ctx, actor, userID); err != nil {
			return err
		}

		var err error

		list, err = s.pats.ListByUser(ctx, userID)

		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list user pats: %w", err)
	}

	return list, nil
}
