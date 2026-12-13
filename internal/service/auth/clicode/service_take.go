package clicode

import (
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Take removes code from the store and returns its grant. The code is gone
// after the first call whatever the caller does with the grant, so a failed
// exchange cannot be retried with a guessed verifier. An unknown or expired
// code is domain.ErrInvalidCredential.
func (s *Store) Take(code string) (Grant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	grant, ok := s.pending[code]
	delete(s.pending, code)

	now := s.now()
	s.purgeExpired(now)

	if !ok || !now.Before(grant.ExpiresAt) {
		return Grant{}, fmt.Errorf("take cli code: %w", domain.ErrInvalidCredential)
	}

	return grant, nil
}
