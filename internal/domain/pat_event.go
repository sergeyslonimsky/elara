package domain

import "time"

type PATEventType string

// PATEvent records an active change of a PAT, on the SessionEvent pattern:
//   - Created: the owner issued the PAT.
//   - Used: the PAT authenticated a request (throttled, like session refresh).
//   - RevokedByUser / RevokedByAdmin / RevokedCascade: someone terminated it.
//
// Passive expiry is not logged, as for sessions: the moment is visible from
// PAT.ExpiresAt. The log is append-only.
const (
	PATEventCreated        PATEventType = "created"
	PATEventUsed           PATEventType = "used"
	PATEventRevokedByUser  PATEventType = "revoked_by_user"
	PATEventRevokedByAdmin PATEventType = "revoked_by_admin"
	PATEventRevokedCascade PATEventType = "revoked_cascade"
)

type PATEvent struct {
	ID        string
	PATID     string
	UserID    string
	Type      PATEventType
	ActorID   string // who caused the event; the owner for created/used
	Reason    string
	IP        string
	Timestamp time.Time
}

func (e *PATEvent) Validate() error {
	if e.ID == "" {
		return NewValidationError("id", "id is required")
	}

	if e.Type == "" {
		return NewValidationError("type", "type is required")
	}

	if e.PATID == "" {
		return NewValidationError("patId", "pat_id is required")
	}

	if e.UserID == "" {
		return NewValidationError("userId", "user_id is required")
	}

	if e.Timestamp.IsZero() {
		return NewValidationError("timestamp", "timestamp is required")
	}

	return nil
}
