package clilogin

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/clicode"
)

// AuthorizeInput is the approval of one CLI login by the signed-in user.
type AuthorizeInput struct {
	UserID      uuid.UUID
	Challenge   string
	RedirectURI string
}

// Authorize mints the one-time code the CLI exchanges for a session of
// in.UserID. The caller has authenticated that user; approving a login for
// yourself needs no permission beyond that.
func (s *Service) Authorize(_ context.Context, in AuthorizeInput) (string, error) {
	if err := domain.ValidatePKCEChallenge(in.Challenge); err != nil {
		return "", fmt.Errorf("authorize cli login: %w", err)
	}

	if err := domain.ValidateCLIRedirectURI(in.RedirectURI); err != nil {
		return "", fmt.Errorf("authorize cli login: %w", err)
	}

	code, err := s.codes.Issue(clicode.IssueInput{
		UserID:      in.UserID,
		Challenge:   in.Challenge,
		RedirectURI: in.RedirectURI,
	})
	if err != nil {
		return "", fmt.Errorf("authorize cli login: %w", err)
	}

	return code, nil
}
