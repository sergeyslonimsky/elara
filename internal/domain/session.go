package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"time"
)

type ClientType string

const (
	ClientTypeWeb ClientType = "web"
	ClientTypeCLI ClientType = "cli"
)

// SessionStatus is where a session stands at a given moment. It is derived
// from RevokedAt and ExpiresAt, never stored.
type SessionStatus string

const (
	SessionStatusActive  SessionStatus = "active"
	SessionStatusRevoked SessionStatus = "revoked"
	SessionStatusExpired SessionStatus = "expired"
)

type Session struct {
	ID         string
	UserID     string
	ClientType ClientType
	IP         string
	UserAgent  string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	RevokedBy  string
}

func (s *Session) IsActive() bool {
	return s.RevokedAt == nil
}

func (s *Session) IsExpired(now time.Time) bool {
	// ExpiresAt is the first instant the session is no longer valid, the same
	// boundary PAT.IsExpired uses.
	return !now.Before(s.ExpiresAt)
}

// EndedBefore reports whether the session stopped authenticating before t:
// it expired or was revoked earlier than t, whichever came first.
func (s *Session) EndedBefore(t time.Time) bool {
	return s.ExpiresAt.Before(t) || (s.RevokedAt != nil && s.RevokedAt.Before(t))
}

func (s *Session) EnsureActive(now time.Time) error {
	if !s.IsActive() {
		return ErrSessionRevoked
	}

	if s.IsExpired(now) {
		return ErrSessionExpired
	}

	return nil
}

// Status reports the session's state at now. Revocation wins over expiry:
// a session revoked before it expired stays "revoked".
func (s *Session) Status(now time.Time) SessionStatus {
	switch {
	case !s.IsActive():
		return SessionStatusRevoked
	case s.IsExpired(now):
		return SessionStatusExpired
	default:
		return SessionStatusActive
	}
}

// Handle is the session's public identifier. See SessionHandle.
func (s *Session) Handle() string {
	return SessionHandle(s.ID)
}

// sessionHandleLen is the length of a session handle: 16 base64url
// characters, 96 bits of the digest.
const sessionHandleLen = 16

// SessionHandle derives the identifier under which a session is shown and
// addressed over the API. The session ID itself is the bearer credential
// (cookie value, CLI Bearer token) and must never leave the server after
// login; the handle is a truncated SHA-256 of it, stable for the session's
// lifetime and useless for authenticating.
func SessionHandle(id string) string {
	sum := sha256.Sum256([]byte(id))

	return base64.RawURLEncoding.EncodeToString(sum[:])[:sessionHandleLen]
}

// sessionIDBytes is the size in bytes of the random session identifier (256 bits).
const sessionIDBytes = 32

// NewSessionID generates a cryptographically random 256-bit session identifier,
// base64 URL-encoded. Never use math/rand for session identifiers.
func NewSessionID() (string, error) {
	b := make([]byte, sessionIDBytes)

	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}

	return base64.URLEncoding.EncodeToString(b), nil
}
