// Package clilogin is the browser login of the elara CLI: a signed-in user
// approves the CLI in the web UI, which mints a one-time code bound to a PKCE
// challenge and the CLI's loopback redirect; the CLI then trades the code and
// its verifier for a CLI session.
package clilogin

import (
	"context"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/clicode"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

//go:generate mockgen -destination=mocks/service_mock.go -package=clilogin_mock -source=service.go

type (
	codeStore interface {
		Issue(in clicode.IssueInput) (string, error)
		Take(code string) (clicode.Grant, error)
	}

	userGetter interface {
		GetByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
	}

	sessionsService interface {
		Create(ctx context.Context, params sessions.CreateParams) (*domain.Session, error)
	}
)

type Service struct {
	txm      storage.Manager
	codes    codeStore
	users    userGetter
	sessions sessionsService
}

func New(txm storage.Manager, codes codeStore, users userGetter, sessionsSvc sessionsService) *Service {
	return &Service{
		txm:      txm,
		codes:    codes,
		users:    users,
		sessions: sessionsSvc,
	}
}
