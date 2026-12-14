package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ListEvents returns a page of the session audit log, newest first.
//
// Authorization: with in.UserID, the rule for that user's sessions
// (the owner, or authz.Scope.RequireManageUser); without, User:Write on the
// global domain, since the log then covers every user. The global log is
// further narrowed to the caller's own events and those of users the caller
// may manage: a User:Write admin must not see the IPs and user agents of an
// account above their own, such as the superadmin.
func (s *Service) ListEvents(
	ctx context.Context,
	actor domain.AuthInfo,
	in ListEventsInput,
) (*domain.Page[*domain.SessionEvent], error) {
	if !in.From.IsZero() && !in.To.IsZero() && !in.From.Before(in.To) {
		return nil, domain.NewValidationError("to", "to must be after from")
	}

	page := in.WithDefaults()

	result, err := storage.InReadTx(ctx, s.txm, func(ctx context.Context) (*domain.Page[*domain.SessionEvent], error) {
		if err := s.authorizeEvents(ctx, actor, in.UserID); err != nil {
			return nil, err
		}

		filter := sessions.EventFilter{
			UserID: in.UserID,
			Type:   in.Type,
			From:   in.From,
			To:     in.To,
			Limit:  page.Limit,
			Offset: page.Offset,
		}

		var visibility *manageableUsers
		if in.UserID == "" {
			visibility = s.newManageableUsers(actor.UserID)
			filter.Visible = func(userID string) bool { return visibility.allows(ctx, userID) }
		}

		events, total, err := s.sessions.ListEvents(ctx, filter)
		if err != nil {
			return nil, fmt.Errorf("list events: %w", err)
		}

		if visibility != nil && visibility.err != nil {
			return nil, visibility.err
		}

		return &domain.Page[*domain.SessionEvent]{
			Items:  events,
			Total:  total,
			Limit:  page.Limit,
			Offset: page.Offset,
		}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list session events: %w", err)
	}

	return result, nil
}

func (s *Service) authorizeEvents(ctx context.Context, actor domain.AuthInfo, userID string) error {
	if userID != "" {
		return s.authorizeTarget(ctx, actor, userID)
	}

	if actor.UserID == "" {
		return domain.ErrUnauthorized
	}

	if !s.pdp.HasGlobal(actor.UserID, domain.ObjectUser, domain.ActionWrite) {
		return domain.ErrForbidden
	}

	return nil
}

// manageableUsers answers, per user ID, whether the actor may see that user's
// session events. Each user is resolved once per request: the audit log holds
// many events per user, and RequireManageUser reads the target's permissions.
type manageableUsers struct {
	scope   userScope
	actor   string
	decided map[string]bool
	err     error
}

func (s *Service) newManageableUsers(actor string) *manageableUsers {
	return &manageableUsers{
		scope:   s.scope,
		actor:   actor,
		decided: map[string]bool{actor: true},
	}
}

// allows hides a user the actor may not manage. Any other failure hides the
// user too and is kept in err, so the call fails instead of returning a
// silently shortened log.
func (m *manageableUsers) allows(ctx context.Context, userID string) bool {
	if ok, seen := m.decided[userID]; seen {
		return ok
	}

	err := m.scope.RequireManageUser(ctx, m.actor, userID)

	switch {
	case err == nil:
		m.decided[userID] = true
	case errors.Is(err, domain.ErrForbidden), errors.Is(err, domain.ErrPermissionEscalation):
		m.decided[userID] = false
	default:
		m.decided[userID] = false
		if m.err == nil {
			m.err = fmt.Errorf("resolve audit visibility of user %s: %w", userID, err)
		}
	}

	return m.decided[userID]
}
