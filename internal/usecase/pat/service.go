// Package pat is the usecase layer of users' personal access tokens: issue,
// list and revoke one's own PATs, list or revoke another user's PATs as an
// admin, and admit a PAT on the etcd port (Login, Authenticate). It owns the
// transaction boundary of every write.
//
// Authorization:
//   - Own PATs need only an authenticated session.
//   - Another user's PATs follow the rule for another user's sessions:
//     authz.Scope.RequireManageUser (User:Write scope + anti-escalation).
//   - Nobody issues a PAT on someone else's behalf; there is no such input.
//   - Login and Authenticate have no session actor: the PAT secret is the
//     credential, and they only decide whether it is still good and whose it
//     is. What it may do is decided by the etcd authorizer (patscope).
package pat

//go:generate mockgen -destination=mocks/service_mock.go -package=pat_mock -source=service.go

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

type (
	patService interface {
		Issue(ctx context.Context, params pats.IssueParams) (*domain.PAT, string, error)
		Get(ctx context.Context, id string) (*domain.PAT, error)
		ListByUser(ctx context.Context, userID string) ([]*domain.PAT, error)
		Revoke(ctx context.Context, id string, params pats.RevokeParams) error
		Validate(ctx context.Context, raw string) (*domain.PAT, error)
		MarkUsed(ctx context.Context, id, ip string) error
		UseDue(pat *domain.PAT) bool
	}

	userScope interface {
		RequireManageUser(ctx context.Context, actor, target string) error
	}

	// userReader loads a PAT's owner so that issuing and authenticating can
	// refuse an owner who is no longer active.
	userReader interface {
		GetByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
	}
)

type Service struct {
	txm   storage.Manager
	pats  patService
	users userReader
	scope userScope

	// recording holds the IDs of PATs whose use is being written right now,
	// so that concurrent requests of a busy PAT open one write transaction
	// when its throttle comes due, not one each.
	recording sync.Map
}

func New(txm storage.Manager, patSvc patService, users userReader, scope userScope) *Service {
	return &Service{
		txm:   txm,
		pats:  patSvc,
		users: users,
		scope: scope,
	}
}
