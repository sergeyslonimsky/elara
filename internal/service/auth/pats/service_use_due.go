package pats

import (
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// UseDue reports whether MarkUsed would record a use of pat now, so that a
// caller can skip opening a write transaction for the uses the throttle drops.
// MarkUsed re-checks inside the transaction; this is only the cheap pre-check.
func (s *Service) UseDue(pat *domain.PAT) bool {
	return useDue(pat, s.clock.Now())
}

// useDue is the throttle rule shared by UseDue and MarkUsed: a use is
// recorded when none was, or the last one is at least usedThrottle old.
func useDue(pat *domain.PAT, now time.Time) bool {
	return pat.LastUsedAt == nil || now.Sub(*pat.LastUsedAt) >= usedThrottle
}
