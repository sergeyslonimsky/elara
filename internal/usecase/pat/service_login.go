package pat

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Login is the PAT branch of the etcd Auth.Authenticate RPC: the checks of
// Authenticate, plus the user name the client sent must be the owner's email,
// compared as at login (domain.NormalizeEmail). The secret is checked first,
// so a name is never compared without a valid PAT. A mismatch is a
// credential failure like any other and wraps domain.ErrInvalidCredential.
func (s *Service) Login(ctx context.Context, name, secret, ip string) error {
	pat, owner, err := s.resolve(ctx, secret)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}

	if !sameEmail(name, owner.Email) {
		return fmt.Errorf("login: pat %s: user name is not the owner's email: %w", pat.ID, domain.ErrInvalidCredential)
	}

	s.markUsed(ctx, pat, ip)

	return nil
}

// sameEmail compares a client-supplied user name with the owner's email the
// way login does. An unparsable name never matches.
func sameEmail(name, ownerEmail string) bool {
	normalized, err := domain.NormalizeEmail(name)
	if err != nil {
		return false
	}

	stored, err := domain.NormalizeEmail(ownerEmail)
	if err != nil {
		return false
	}

	return normalized == stored
}
