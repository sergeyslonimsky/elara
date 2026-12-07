package pats

import (
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// usedThrottle is how often a PAT's last-used fields and its "used" event are
// written, like session refresh: a busy client must not write on every call.
const usedThrottle = 60 * time.Second

// maxExpirySkew tolerates a client clock running ahead of the server's: an
// expiry at "now + MaxTTL" computed by the client must not be rejected
// because the server's now is a little behind.
const maxExpirySkew = time.Minute

// Limits bound the expiry of a PAT: DefaultTTL applies when the owner gives
// none, and no PAT may outlive MaxTTL from its issue.
type Limits struct {
	DefaultTTL time.Duration
	MaxTTL     time.Duration
}

// IssueParams holds the inputs of a new PAT. ExpiresAt nil means the default
// lifetime.
type IssueParams struct {
	UserID    string
	Name      string
	Scope     domain.PATScope
	ExpiresAt *time.Time
	IP        string
}

// RevokeParams describes who revokes a PAT and why.
type RevokeParams struct {
	ActorID string
	Reason  string
	Type    domain.PATEventType
}
