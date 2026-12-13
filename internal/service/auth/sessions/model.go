package sessions

import (
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

const (
	defaultWebTTL    = 8 * time.Hour
	defaultCLITTL    = 30 * 24 * time.Hour
	maxWebSlidingTTL = 30 * 24 * time.Hour
	refreshThrottle  = 60 * time.Second
	refreshMinDelta  = 5 * time.Minute
)

// CreateParams holds the inputs required to open a new session.
type CreateParams struct {
	UserID     string
	ClientType string
	IP         string
	UserAgent  string
}

// EventFilter controls which session events are returned by ListEvents.
// Zero fields do not filter: an empty UserID means every user, an empty Type
// every type, a zero From or To an open end. From is inclusive, To exclusive.
// Limit and Offset window the filtered result, newest first; Limit ≤ 0 means
// everything from Offset on.
type EventFilter struct {
	UserID string
	Type   domain.SessionEventType
	From   time.Time
	To     time.Time
	Limit  int
	Offset int
}

func (f EventFilter) matches(e *domain.SessionEvent) bool {
	if f.Type != "" && e.Type != f.Type {
		return false
	}

	if !f.From.IsZero() && e.Timestamp.Before(f.From) {
		return false
	}

	if !f.To.IsZero() && !e.Timestamp.Before(f.To) {
		return false
	}

	return true
}
