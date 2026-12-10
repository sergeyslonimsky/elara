package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// PATSecretPrefix starts every personal access token secret. It is what
	// routes a credential on the etcd port to the PAT path; a service Token
	// secret never carries it.
	PATSecretPrefix = "elp_"

	// patSecretBytes is the entropy of a PAT secret (256 bits).
	patSecretBytes = 32

	// MaxPATNameLen caps the free-text name the owner gives a PAT.
	MaxPATNameLen = 128
)

// PAT is a personal access token: a user-bound credential for a human using
// etcdctl or a script against the etcd-compatible port.
//
// A PAT carries no rights of its own. At use time it gets the owner's current
// rights from their groups, narrowed by Scope. It is NOT a service Token
// (see token.go) and the two never share logic.
//
// A PAT is immutable after issue except for its last-used fields and
// revocation: to change the name, scope or expiry the owner revokes it and
// issues a new one.
type PAT struct {
	ID     string
	UserID string
	// Name is free text for the owner's orientation. It is not unique and
	// never takes part in authentication.
	Name       string
	SecretHash string // SHA-256 hex of the raw secret
	Scope      PATScope
	CreatedAt  time.Time
	ExpiresAt  time.Time // mandatory
	LastUsedAt *time.Time
	LastUsedIP string
	RevokedAt  *time.Time
	RevokedBy  string
}

// PATScope narrows what a PAT may do below its owner's rights. It never
// grants anything the owner does not hold. The zero value narrows nothing.
type PATScope struct {
	// ReadOnly refuses every write.
	ReadOnly bool
	// Namespaces, when non-empty, confines the PAT to these namespaces.
	Namespaces []string
}

// NarrowsNamespaces reports whether the scope confines the PAT to a subset of
// namespaces. Such a PAT can never use a range that is not confined to one
// namespace, nor an operation that needs every namespace.
func (s PATScope) NarrowsNamespaces() bool {
	return len(s.Namespaces) > 0
}

// AllowsNamespace reports whether the scope lets the PAT reach namespace ns.
func (s PATScope) AllowsNamespace(ns string) bool {
	return !s.NarrowsNamespaces() || slices.Contains(s.Namespaces, ns)
}

// AllowsAction reports whether the scope lets the PAT perform action. Only
// read and write are meaningful for a PAT; anything else is refused.
func (s PATScope) AllowsAction(action Action) bool {
	switch action {
	case ActionRead:
		return true
	case ActionWrite:
		return !s.ReadOnly
	default:
		return false
	}
}

// Normalize returns the scope with its namespaces de-duplicated and sorted, and
// validates each of them. Names are kept byte for byte: a namespace may begin
// or end with whitespace (ADR 0005), so trimming would name another one.
func (s PATScope) Normalize() (PATScope, error) {
	out := PATScope{ReadOnly: s.ReadOnly}

	for _, ns := range s.Namespaces {
		if err := ValidateNamespaceName("scope.namespaces", ns); err != nil {
			return PATScope{}, err
		}

		if !slices.Contains(out.Namespaces, ns) {
			out.Namespaces = append(out.Namespaces, ns)
		}
	}

	slices.Sort(out.Namespaces)

	return out, nil
}

// IsRevoked reports whether the PAT was revoked.
func (p *PAT) IsRevoked() bool {
	return p.RevokedAt != nil
}

// IsExpired reports whether the PAT's expiry has passed at now.
func (p *PAT) IsExpired(now time.Time) bool {
	return !now.Before(p.ExpiresAt)
}

// EnsureUsable returns ErrPATRevoked or ErrPATExpired when the PAT can no
// longer authenticate at now.
func (p *PAT) EnsureUsable(now time.Time) error {
	if p.IsRevoked() {
		return ErrPATRevoked
	}

	if p.IsExpired(now) {
		return ErrPATExpired
	}

	return nil
}

// Validate checks the invariants of a PAT about to be stored.
func (p *PAT) Validate() error {
	if p.ID == "" {
		return NewValidationError("id", "id is required")
	}

	if p.UserID == "" {
		return NewValidationError("userId", "user_id is required")
	}

	if err := ValidatePATName(p.Name); err != nil {
		return err
	}

	if p.SecretHash == "" {
		return NewValidationError("secretHash", "secret hash is required")
	}

	if p.CreatedAt.IsZero() {
		return NewValidationError("createdAt", "created_at is required")
	}

	if !p.ExpiresAt.After(p.CreatedAt) {
		return NewValidationError("expiresAt", "expires_at must be after created_at")
	}

	return nil
}

// ValidatePATName checks the owner-given name of a PAT.
func ValidatePATName(name string) error {
	if strings.TrimSpace(name) == "" {
		return NewValidationError("name", "name is required")
	}

	if utf8.RuneCountInString(name) > MaxPATNameLen {
		return NewValidationError("name", fmt.Sprintf("name must be at most %d characters", MaxPATNameLen))
	}

	return nil
}

// IsPATSecret reports whether raw has the shape of a PAT secret. The prefix
// alone decides; nothing is looked up.
func IsPATSecret(raw string) bool {
	return strings.HasPrefix(raw, PATSecretPrefix)
}

// NewPATSecret returns a fresh PAT secret and the hash it is stored under.
func NewPATSecret() (string, string, error) {
	b := make([]byte, patSecretBytes)

	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("generate pat secret: %w", err)
	}

	raw := PATSecretPrefix + base64.RawURLEncoding.EncodeToString(b)

	return raw, HashPATSecret(raw), nil
}

// HashPATSecret returns the SHA-256 hex digest under which a PAT secret is
// stored. The secret is 256 random bits, not a human-chosen password, so a
// fast deterministic hash is enough and lets every request find its PAT by
// hash.
func HashPATSecret(raw string) string {
	sum := sha256.Sum256([]byte(raw))

	return hex.EncodeToString(sum[:])
}
