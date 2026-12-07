package pat

import (
	"context"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// RevokeMine revokes one of actor's own PATs. A PAT of another user answers
// domain.ErrNotFound, exactly like a missing one, so the call cannot probe
// other users' PAT IDs.
func (s *Service) RevokeMine(ctx context.Context, actor domain.AuthInfo, id string) error {
	if actor.UserID == "" {
		return domain.ErrUnauthorized
	}

	err := s.revokeOwned(ctx, actor.UserID, id, pats.RevokeParams{
		ActorID: actor.UserID,
		Reason:  "revoked by owner",
		Type:    domain.PATEventRevokedByUser,
	})
	if err != nil {
		return fmt.Errorf("revoke own pat: %w", err)
	}

	return nil
}

// RevokeForUser revokes userID's PAT id. For anyone but the owner it requires
// authz.Scope.RequireManageUser on userID and records revoked_by_admin.
func (s *Service) RevokeForUser(
	ctx context.Context,
	actor domain.AuthInfo,
	userID, id string,
) error {
	params := pats.RevokeParams{
		ActorID: actor.UserID,
		Reason:  "revoked by admin",
		Type:    domain.PATEventRevokedByAdmin,
	}

	if actor.UserID != "" && actor.UserID == userID {
		params.Reason = "revoked by owner"
		params.Type = domain.PATEventRevokedByUser
	}

	err := s.txm.WithTx(ctx, func(ctx context.Context) error {
		if err := s.authorizeTarget(ctx, actor, userID); err != nil {
			return err
		}

		return s.revokeOwned(ctx, userID, id, params)
	})
	if err != nil {
		return fmt.Errorf("revoke user pat: %w", err)
	}

	return nil
}

// revokeOwned revokes the PAT id if it belongs to ownerID, and answers
// domain.ErrNotFound otherwise.
func (s *Service) revokeOwned(ctx context.Context, ownerID, id string, params pats.RevokeParams) error {
	return s.txm.WithTx(ctx, func(ctx context.Context) error {
		pat, err := s.pats.Get(ctx, id)
		if errors.Is(err, storage.ErrResourceNotFound) {
			return domain.ErrNotFound
		}

		if err != nil {
			return fmt.Errorf("get pat: %w", err)
		}

		if pat.UserID != ownerID {
			return domain.ErrNotFound
		}

		if err := s.pats.Revoke(ctx, id, params); err != nil {
			return fmt.Errorf("revoke pat: %w", err)
		}

		return nil
	})
}
