package pats

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Issue creates a PAT for params.UserID and records a Created event. It
// returns the PAT and its raw secret; the secret is never stored and cannot
// be retrieved again.
//
// Expiry is mandatory: nil gets the default lifetime; a time not in the
// future, or beyond the maximum lifetime from now, is a validation error.
// The PAT row and the event should land in one transaction (the caller's).
func (s *Service) Issue(ctx context.Context, params IssueParams) (*domain.PAT, string, error) {
	now := s.clock.Now()

	if err := domain.ValidatePATName(params.Name); err != nil {
		return nil, "", fmt.Errorf("pats: issue: %w", err)
	}

	expiresAt, err := s.resolveExpiry(params, now)
	if err != nil {
		return nil, "", fmt.Errorf("pats: issue: %w", err)
	}

	scope, err := params.Scope.Normalize()
	if err != nil {
		return nil, "", fmt.Errorf("pats: issue: %w", err)
	}

	raw, hash, err := domain.NewPATSecret()
	if err != nil {
		return nil, "", fmt.Errorf("pats: issue: %w", err)
	}

	pat := &domain.PAT{
		ID:         uuid.NewString(),
		UserID:     params.UserID,
		Name:       strings.TrimSpace(params.Name),
		SecretHash: hash,
		Scope:      scope,
		CreatedAt:  now,
		ExpiresAt:  expiresAt,
	}

	event, err := newEvent(pat, domain.PATEventCreated, params.UserID, "", params.IP, now)
	if err != nil {
		return nil, "", fmt.Errorf("pats: issue: %w", err)
	}

	if err := s.repo.Create(ctx, pat); err != nil {
		return nil, "", fmt.Errorf("pats: issue: %w", err)
	}

	if err := s.appendEvent(ctx, event); err != nil {
		return nil, "", fmt.Errorf("pats: issue: %w", err)
	}

	return pat, raw, nil
}

func (s *Service) resolveExpiry(params IssueParams, now time.Time) (time.Time, error) {
	if params.ExpiresAt == nil {
		return now.Add(s.limits.DefaultTTL), nil
	}

	expiresAt := *params.ExpiresAt

	if !expiresAt.After(now) {
		return time.Time{}, domain.NewValidationError("expiresAt", "expires_at must be in the future")
	}

	if expiresAt.After(now.Add(s.limits.MaxTTL + maxExpirySkew)) {
		return time.Time{}, domain.NewValidationError(
			"expiresAt",
			fmt.Sprintf("expires_at must be at most %s from now", s.limits.MaxTTL),
		)
	}

	return expiresAt, nil
}
