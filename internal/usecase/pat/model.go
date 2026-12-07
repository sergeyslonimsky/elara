package pat

import (
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// IssueInput is what the owner chooses for a new PAT. ExpiresAt nil means the
// configured default lifetime.
type IssueInput struct {
	Name      string
	Scope     domain.PATScope
	ExpiresAt *time.Time
	IP        string
}
