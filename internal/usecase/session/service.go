// Package session is the usecase layer of users' login sessions: list and
// revoke one's own sessions, list or terminate another user's sessions as an
// admin, and read the session audit log. It owns the transaction boundary of
// every revocation, so the session row and its audit event land together.
//
// Sessions are addressed by handle (domain.SessionHandle), never by their
// secret ID, which is the bearer credential.
//
// Authorization:
//   - Own sessions need only an authenticated session.
//   - Another user's sessions and events: authz.Scope.RequireManageUser
//     (User:Write scope + anti-escalation), the rule for deactivating them.
//   - The audit log of every user: User:Write on the global domain, and it
//     shows only the caller's events and those of users the caller may
//     manage.
package session

//go:generate mockgen -destination=mocks/service_mock.go -package=session_mock -source=service.go

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

type (
	sessionService interface {
		ListMine(ctx context.Context, userID string) ([]*domain.Session, error)
		ListByUser(ctx context.Context, targetID string) ([]*domain.Session, error)
		Revoke(ctx context.Context, id, revokedBy, reason string, eventType domain.SessionEventType) error
		ListEvents(ctx context.Context, filter sessions.EventFilter) ([]*domain.SessionEvent, int, error)
	}

	userScope interface {
		RequireManageUser(ctx context.Context, actor, target string) error
	}

	pdp interface {
		HasGlobal(actor string, object domain.Object, action domain.Action) bool
	}
)

type Service struct {
	txm      storage.Manager
	sessions sessionService
	scope    userScope
	pdp      pdp
}

func New(txm storage.Manager, sessionSvc sessionService, scope userScope, pdp pdp) *Service {
	return &Service{
		txm:      txm,
		sessions: sessionSvc,
		scope:    scope,
		pdp:      pdp,
	}
}
