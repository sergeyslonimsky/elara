package clilogin

import (
	"context"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ExchangeInput is the CLI's half of the login: the code it received on its
// loopback listener and the PKCE verifier only it knows.
type ExchangeInput struct {
	Code        string
	Verifier    string
	RedirectURI string
	IP          string
	UserAgent   string
}

// Exchange consumes the code and opens a CLI session for the user who
// approved it. Every failure about the code itself is
// domain.ErrInvalidCredential, so a caller learns nothing about which check
// failed; the code is spent either way.
func (s *Service) Exchange(ctx context.Context, in ExchangeInput) (*domain.User, *domain.Session, error) {
	grant, err := s.codes.Take(in.Code)
	if err != nil {
		return nil, nil, fmt.Errorf("exchange cli code: %w", err)
	}

	if grant.RedirectURI != in.RedirectURI || !domain.VerifyPKCE(in.Verifier, grant.Challenge) {
		return nil, nil, fmt.Errorf("exchange cli code: %w", domain.ErrInvalidCredential)
	}

	// The approval is up to a minute old: the account may have been
	// deactivated in between.
	user, err := s.users.GetByID(ctx, grant.UserID)
	if errors.Is(err, storage.ErrResourceNotFound) || errors.Is(err, domain.ErrNotFound) {
		return nil, nil, fmt.Errorf("exchange cli code: user gone: %w", domain.ErrInvalidCredential)
	}

	if err != nil {
		return nil, nil, fmt.Errorf("exchange cli code: get user: %w", err)
	}

	if user.Status != domain.UserStatusActive {
		return nil, nil, fmt.Errorf("exchange cli code: %w", domain.ErrUserDeactivated)
	}

	sess, err := storage.InTx(ctx, s.txm, func(ctx context.Context) (*domain.Session, error) {
		newSess, err := s.sessions.Create(ctx, sessions.CreateParams{
			UserID:     user.ID.String(),
			ClientType: string(domain.ClientTypeCLI),
			IP:         in.IP,
			UserAgent:  in.UserAgent,
		})
		if err != nil {
			return nil, fmt.Errorf("create session: %w", err)
		}

		return newSess, nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("exchange cli code: %w", err)
	}

	return user, sess, nil
}
