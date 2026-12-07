// Package pats implements the lifecycle of users' personal access tokens:
// issue, validate, mark used, list and revoke.
//
// It is transaction-agnostic like the sessions service: it never opens a
// transaction. Usecases wrap multi-step calls in storage.Manager.WithTx and
// the repositories join the transaction carried by ctx.
//
// A PAT is not a service Token and this package shares nothing with the
// token usecase.
package pats

//go:generate mockgen -destination=mocks/service_mock.go -package=pats_mock -source=service.go

import (
	"context"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

type (
	// repository is the read/write surface for individual PATs.
	repository interface {
		Create(ctx context.Context, p *domain.PAT) error
		Get(ctx context.Context, id string) (*domain.PAT, error)
		GetByHash(ctx context.Context, hash string) (*domain.PAT, error)
		Update(ctx context.Context, p *domain.PAT) error
		ListByUser(ctx context.Context, userID string) ([]*domain.PAT, error)
	}

	// eventRepository is the append-only surface for PAT audit events.
	eventRepository interface {
		Append(ctx context.Context, e *domain.PATEvent) error
	}

	// Clock abstracts time.Now() for test injection.
	Clock interface {
		Now() time.Time
	}
)

// Service implements the PAT lifecycle. See the package comment for the
// transaction contract.
type Service struct {
	repo   repository
	events eventRepository
	clock  Clock
	limits Limits
}

// New constructs a Service. limits bound the expiry of every issued PAT.
func New(repo repository, events eventRepository, clock Clock, limits Limits) *Service {
	return &Service{
		repo:   repo,
		events: events,
		clock:  clock,
		limits: limits,
	}
}
