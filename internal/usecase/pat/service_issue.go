package pat

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
)

// Issue creates a PAT owned by actor and returns it with its raw secret,
// which is shown once and never stored. The owner is always the caller.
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
