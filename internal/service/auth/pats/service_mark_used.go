package pats

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// MarkUsed records that the PAT id authenticated a request from ip: it sets
// the last-used fields and appends a Used event. Like session refresh it is
// throttled — a write happens at most once per usedThrottle — and it is a
// silent no-op for a PAT that stopped being usable since the caller
// validated it, so a concurrent revoke never gets a Used event after it.
func (s *Service) MarkUsed(ctx context.Context, id, ip string) error {
	pat, err := s.repo.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("pats: mark used: %w", err)
	}

	now := s.clock.Now()

	if err := pat.EnsureUsable(now); err != nil {
		return nil //nolint:nilerr // revoked or expired since validation: no Used event, not a failure
	}

	if !useDue(pat, now) {
		return nil
	}

	pat.LastUsedAt = &now
	pat.LastUsedIP = ip

	event, err := newEvent(pat, domain.PATEventUsed, pat.UserID, "", ip, now)
	if err != nil {
		return fmt.Errorf("pats: mark used: %w", err)
	}

	if err := s.repo.Update(ctx, pat); err != nil {
		return fmt.Errorf("pats: mark used: %w", err)
	}

	if err := s.appendEvent(ctx, event); err != nil {
		return fmt.Errorf("pats: mark used: %w", err)
	}

	return nil
}
