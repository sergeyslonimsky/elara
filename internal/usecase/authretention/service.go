// Package authretention deletes what the auth subsystem would otherwise keep
// forever: sessions long past their end, and session and PAT events older than
// the audit retention.
package authretention

import (
	"context"
	"time"

	"github.com/sergeyslonimsky/elara/internal/storage"
)

//go:generate mockgen -destination=mocks/service_mock.go -package=authretention_mock -source=service.go

// purger is one bucket the retention walks: the sessions, or an event log.
type purger interface {
	// PurgeBefore deletes, of at most limit rows following the key after, the
	// ones that ended or were recorded before cutoff, and reports how many it
	// deleted and the key to resume after ("" once the walk is complete).
	PurgeBefore(ctx context.Context, cutoff time.Time, after string, limit int) (storage.PurgeBatch, error)
}

type Service struct {
	txm           storage.Manager
	sessions      purger
	sessionEvents purger
	patEvents     purger
}

func New(txm storage.Manager, sessions, sessionEvents, patEvents purger) *Service {
	return &Service{
		txm:           txm,
		sessions:      sessions,
		sessionEvents: sessionEvents,
		patEvents:     patEvents,
	}
}
