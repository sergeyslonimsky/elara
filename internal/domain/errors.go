package domain

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound             = errors.New("not found")
	ErrAlreadyExists        = errors.New("already exists")
	ErrVersionConflict      = errors.New("version conflict")
	ErrSystemImmutable      = errors.New("system entity is immutable")
	ErrPermissionEscalation = errors.New("permission escalation")
	ErrInvalidFormat        = errors.New("invalid format")
	ErrInvalidContent       = errors.New("invalid content")
	ErrLocked               = errors.New("config is locked")
	// ErrNamespaceLocked wraps ErrLocked so callers can attribute the cause
	// (e.g. for metrics) while still matching errors.Is(err, ErrLocked).
	ErrNamespaceLocked = fmt.Errorf("namespace is locked: %w", ErrLocked)
	ErrUnauthorized    = errors.New("unauthorized")
	ErrForbidden       = errors.New("forbidden")
	// ErrInvalidCredential is the one wire-level "authentication failed"
	// class shared by service Tokens and PATs. The two share this sentinel
	// and nothing else: each wraps it with its own, more specific error.
	ErrInvalidCredential      = errors.New("invalid credential")
	ErrPasswordChangeRequired = errors.New("password change required")
	ErrFeatureNotAvailable    = errors.New("feature not available")
	ErrSessionNotFound        = errors.New("session not found")
	ErrSessionExpired         = errors.New("session expired")
	ErrSessionRevoked         = errors.New("session revoked")
	// ErrTooManyRequests is a bounded in-memory resource that is full.
	ErrTooManyRequests = errors.New("too many requests")
	// ErrFutureRevision is a read at a revision the store has not reached.
	ErrFutureRevision = errors.New("revision is in the future")
	// ErrRevisionUnavailable is a read at a past revision the store cannot
	// answer exactly; etcd calls such a revision compacted.
	ErrRevisionUnavailable = errors.New("revision is no longer available")
	// ErrWatchLagged ends a watch subscription whose subscriber fell so far
	// behind that the next event did not fit its buffer: every event before it
	// was delivered, none after it will be, and the subscriber must catch up
	// some other way.
	ErrWatchLagged = errors.New("watch subscriber fell behind")
	// ErrKeyNotFound is a Put that keeps part of the key's current state (etcd's
	// ignore_value and ignore_lease) against a key that does not exist. It wraps
	// ErrNotFound.
	ErrKeyNotFound = fmt.Errorf("key %w", ErrNotFound)
	// ErrPATRevoked and ErrPATExpired wrap ErrInvalidCredential: on the wire every
	// PAT authentication failure looks the same; the reason is for logs.
	ErrPATRevoked      = fmt.Errorf("personal access token revoked: %w", ErrInvalidCredential)
	ErrPATExpired      = fmt.Errorf("personal access token expired: %w", ErrInvalidCredential)
	ErrUserDeactivated = errors.New("user is deactivated")
	ErrIdentityTaken   = errors.New("identity already taken")
	// ErrInvalidIdentityProvider is returned by NewIdentity when the provider
	// tag is neither ProviderBasic nor an OIDC variant ("oidc" / "oidc:<id>").
	// This is a programming error (typo in code), not user input.
	ErrInvalidIdentityProvider = errors.New("invalid identity provider")
	ErrEmailTaken              = errors.New("email already taken")
	// ErrTokenUsernameTaken is returned when a generated token Username
	// collides with an existing one; the usecase regenerates the suffix.
	ErrTokenUsernameTaken     = errors.New("token username already taken")
	ErrCanonicalNameImmutable = errors.New("canonical name is immutable")
	// ErrIdentityNotProvisioned is returned when an identity (provider+subject)
	// has no corresponding user record. JIT-provisioning is not supported;
	// admins must pre-provision users.
	ErrIdentityNotProvisioned = errors.New("identity not provisioned")
	ErrLeaseNotFound          = errors.New("lease not found")
	ErrLeaseExpired           = errors.New("lease expired")
	ErrLeaseTTLInvalid        = errors.New("lease ttl must be positive")
	ErrLeaseExists            = errors.New("lease already exists")
	// ErrLeaseIDExhausted means several generated IDs in a row were already
	// taken. On a 63-bit random space that is not bad luck — it points at a
	// broken source of randomness.
	ErrLeaseIDExhausted = errors.New("could not allocate a free lease id")
)

type ValidationError struct {
	Field   string
	Message string
}

func NewValidationError(field, message string) *ValidationError {
	return &ValidationError{Field: field, Message: message}
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("validation: %s: %s", e.Field, e.Message)
	}

	return "validation: " + e.Message
}

func IsValidationError(err error) bool {
	var ve *ValidationError

	return errors.As(err, &ve)
}

func NewLockedError(path string) error {
	return fmt.Errorf("config %q: %w", path, ErrLocked)
}

func NewInvalidFormatError(format string) error {
	return fmt.Errorf("%w: %s (supported: json, yaml)", ErrInvalidFormat, format)
}

func NewNotFoundError(resource, identifier string) error {
	return fmt.Errorf("%s %q: %w", resource, identifier, ErrNotFound)
}

func NewAlreadyExistsError(resource, identifier string) error {
	return fmt.Errorf("%s %q: %w", resource, identifier, ErrAlreadyExists)
}

func NewConflictError(expected, actual int64) error {
	return fmt.Errorf("expected version %d, got %d: %w", expected, actual, ErrVersionConflict)
}

// CheckVersion compares the optional caller-supplied expected version
// against the current value. Nil expected means the caller opted out of
// optimistic concurrency; matching values pass; a mismatch returns
// ErrVersionConflict.
//
// Lives here rather than in a usecase package so every Update* flow that
// exposes optimistic locking shares the same contract.
func CheckVersion(expected *int64, current int64) error {
	if expected == nil {
		return nil
	}
	if *expected != current {
		return ErrVersionConflict
	}

	return nil
}
