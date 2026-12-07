package pat

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Issue creates a PAT owned by actor and returns it with its raw secret,
// which is shown once and never stored. The owner is always the caller.
//
// The owner is re-read inside the transaction and must be active: the
// session check happened before it, and a deactivation committed in between
// would otherwise leave a live PAT that the cascade never saw.
func (s *Service) Issue(
	ctx context.Context,
	actor domain.AuthInfo,
	in IssueInput,
) (*domain.PAT, string, error) {
	if actor.UserID == "" {
		return nil, "", domain.ErrUnauthorized
	}

	var (
		issued *domain.PAT
		secret string
	)

	err := s.txm.WithTx(ctx, func(ctx context.Context) error {
		if err := s.ensureActiveOwner(ctx, actor.UserID); err != nil {
			return err
		}

		var err error

		issued, secret, err = s.pats.Issue(ctx, pats.IssueParams{
			UserID:    actor.UserID,
			Name:      in.Name,
			Scope:     in.Scope,
			ExpiresAt: in.ExpiresAt,
			IP:        in.IP,
		})

		return err
	})
	if err != nil {
		return nil, "", fmt.Errorf("issue pat: %w", err)
	}

	return issued, secret, nil
}

func (s *Service) ensureActiveOwner(ctx context.Context, userID string) error {
	id, err := uuid.Parse(userID)
	if err != nil {
		return fmt.Errorf("owner id: %w", domain.ErrUnauthorized)
	}

	owner, err := s.users.GetByID(ctx, id)
	if errors.Is(err, storage.ErrResourceNotFound) {
		return fmt.Errorf("owner: %w", domain.ErrUnauthorized)
	}

	if err != nil {
		return fmt.Errorf("get owner: %w", err)
	}

	if owner.Status != domain.UserStatusActive {
		return domain.ErrUserDeactivated
	}

	return nil
}
