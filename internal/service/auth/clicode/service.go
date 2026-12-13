// Package clicode holds the one-time codes of the CLI's browser login.
//
// A code lives for CodeTTL and only in this process's memory: it is a
// hand-off between two requests a minute apart, not state worth a write to
// disk. A restart drops the pending codes, and the CLI simply logs in again.
package clicode

import (
	"sync"
	"time"
)

const (
	// CodeTTL is how long a code stays exchangeable after it was issued.
	CodeTTL = 60 * time.Second
	// MaxPending bounds the store as a whole.
	MaxPending = 256
	// MaxPendingPerUser bounds what one user can hold, so a single account
	// cannot fill the store for everyone else.
	MaxPendingPerUser = 5

	codeBytes = 32
)

// Store is a bounded, in-memory, single-use code store. It is safe for
// concurrent use.
type Store struct {
	mu      sync.Mutex
	pending map[string]Grant
	now     func() time.Time
}

// New returns an empty Store reading the time from now.
func New(now func() time.Time) *Store {
	return &Store{
		pending: make(map[string]Grant),
		now:     now,
	}
}

// purgeExpired drops every expired code. The caller holds s.mu.
func (s *Store) purgeExpired(now time.Time) {
	for code, grant := range s.pending {
		if !now.Before(grant.ExpiresAt) {
			delete(s.pending, code)
		}
	}
}
