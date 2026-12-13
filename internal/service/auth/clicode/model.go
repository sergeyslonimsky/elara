package clicode

import (
	"time"

	"github.com/google/uuid"
)

// Grant is what a code stands for: the user who approved the login, and the
// PKCE challenge and redirect URI the code is bound to.
type Grant struct {
	UserID      uuid.UUID
	Challenge   string
	RedirectURI string
	ExpiresAt   time.Time
}
