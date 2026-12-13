package clicode

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// IssueInput is what a new code is bound to.
type IssueInput struct {
	UserID      uuid.UUID
	Challenge   string
	RedirectURI string
}

// Issue stores a new code for in and returns it. It fails with
// domain.ErrTooManyRequests when the store or the user's share of it is full.
func (s *Store) Issue(in IssueInput) (string, error) {
	b := make([]byte, codeBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("issue cli code: %w", err)
	}

	code := base64.RawURLEncoding.EncodeToString(b)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	s.purgeExpired(now)

	if len(s.pending) >= MaxPending {
		return "", fmt.Errorf("issue cli code: pending codes: %w", domain.ErrTooManyRequests)
	}

	perUser := 0

	for _, grant := range s.pending {
		if grant.UserID == in.UserID {
			perUser++
		}
	}

	if perUser >= MaxPendingPerUser {
		return "", fmt.Errorf("issue cli code: pending codes for user: %w", domain.ErrTooManyRequests)
	}

	s.pending[code] = Grant{
		UserID:      in.UserID,
		Challenge:   in.Challenge,
		RedirectURI: in.RedirectURI,
		ExpiresAt:   now.Add(CodeTTL),
	}

	return code, nil
}
