package session

import (
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// TerminateInput names the session an admin ends. Reason is recorded on the
// audit event; empty means a generic reason.
type TerminateInput struct {
	UserID string
	Handle string
	Reason string
}

// ListEventsInput filters the session audit log. Zero fields do not filter:
// an empty UserID means every user, an empty Type every type, a zero From or
// To an open end. From is inclusive, To exclusive.
type ListEventsInput struct {
	domain.PageParams

	UserID string
	Type   domain.SessionEventType
	From   time.Time
	To     time.Time
}

// revokeParams is how a revocation is recorded: who, why, and as which
// audit event type.
type revokeParams struct {
	actorID   string
	reason    string
	eventType domain.SessionEventType
}
