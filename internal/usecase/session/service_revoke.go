package session

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

const (
	reasonRevokedByOwner    = "revoked by owner"
	reasonOthersRevoked     = "other sessions revoked by owner"
	reasonTerminatedByAdmin = "terminated by admin"
)

// RevokeMine revokes one of actor's own sessions, the current one included:
// revoking it logs the caller out. A handle of another user's session answers
// domain.ErrNotFound, exactly like an unknown one.
func (s *Service) RevokeMine(ctx context.Context, actor domain.AuthInfo, handle string) error {
	if actor.UserID == "" {
		return domain.ErrUnauthorized
	}

	err := s.txm.WithTx(ctx, func(ctx context.Context) error {
		return s.revokeOwned(ctx, actor.UserID, handle, revokeParams{
			actorID:   actor.UserID,
			reason:    reasonRevokedByOwner,
			eventType: domain.SessionEventRevokedByUser,
		})
	})
	if err != nil {
		return fmt.Errorf("revoke own session: %w", err)
	}

	return nil
}

// RevokeMyOthers revokes every active session of actor except currentID, the
// session making the request, and returns how many it revoked.
func (s *Service) RevokeMyOthers(ctx context.Context, actor domain.AuthInfo, currentID string) (int, error) {
	if actor.UserID == "" || currentID == "" {
		return 0, domain.ErrUnauthorized
	}

	revoked, err := storage.InTx(ctx, s.txm, func(ctx context.Context) (int, error) {
		active, err := s.sessions.ListMine(ctx, actor.UserID)
		if err != nil {
			return 0, fmt.Errorf("list active sessions: %w", err)
		}

		var count int

		for _, sess := range active {
			if sess.ID == currentID {
				continue
			}

			err := s.sessions.Revoke(ctx, sess.ID, actor.UserID, reasonOthersRevoked, domain.SessionEventRevokedByUser)
			if err != nil {
				return 0, fmt.Errorf("revoke session: %w", err)
			}

			count++
		}

		return count, nil
	})
	if err != nil {
		return 0, fmt.Errorf("revoke other own sessions: %w", err)
	}

	return revoked, nil
}

// Terminate ends one of in.UserID's sessions. For anyone but the owner it
// requires authz.Scope.RequireManageUser on the owner and records
// revoked_by_admin with in.Reason; the owner terminating their own session is
// recorded as revoked_by_user.
//
// The owner is authorized before the session is looked up, and the session
// must belong to that owner, so a handle cannot be probed across users.
func (s *Service) Terminate(ctx context.Context, actor domain.AuthInfo, in TerminateInput) error {
	params := revokeParams{
		actorID:   actor.UserID,
		reason:    in.Reason,
		eventType: domain.SessionEventRevokedByAdmin,
	}

	if params.reason == "" {
		params.reason = reasonTerminatedByAdmin
	}

	if actor.UserID != "" && actor.UserID == in.UserID {
		params.eventType = domain.SessionEventRevokedByUser
	}

	err := s.txm.WithTx(ctx, func(ctx context.Context) error {
		if err := s.authorizeTarget(ctx, actor, in.UserID); err != nil {
			return err
		}

		return s.revokeOwned(ctx, in.UserID, in.Handle, params)
	})
	if err != nil {
		return fmt.Errorf("terminate session: %w", err)
	}

	return nil
}

// revokeOwned revokes ownerID's session with the given handle and answers
// domain.ErrNotFound when ownerID has none. Must run inside the caller's
// transaction.
func (s *Service) revokeOwned(ctx context.Context, ownerID, handle string, params revokeParams) error {
	list, err := s.sessions.ListByUser(ctx, ownerID)
	if err != nil {
		return fmt.Errorf("list sessions: %w", err)
	}

	for _, sess := range list {
		if sess.Handle() != handle {
			continue
		}

		if err := s.sessions.Revoke(ctx, sess.ID, params.actorID, params.reason, params.eventType); err != nil {
			return fmt.Errorf("revoke session: %w", err)
		}

		return nil
	}

	return domain.ErrNotFound
}
