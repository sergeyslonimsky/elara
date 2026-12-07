// Package retention bounds the stored revision history to a window of the
// newest revisions, the way etcd's revision-mode auto-compaction does.
package retention

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

//go:generate mockgen -destination=mocks/service_mock.go -package=retention_mock -source=service.go

type history interface {
	RevisionBounds(ctx context.Context) (domain.RevisionBounds, error)
	// AdvanceCompactRevision raises the compacted revision to rev, never
	// lowering it, and returns the compacted revision now stored.
	AdvanceCompactRevision(ctx context.Context, rev int64) (int64, error)
	// PruneHistory discards one batch of the history at or below upTo and
	// reports whether nothing is left to discard there.
	PruneHistory(ctx context.Context, upTo int64, limit int) (bool, error)
}

type Service struct {
	txm     storage.Manager
	history history
}

func New(txm storage.Manager, history history) *Service {
	return &Service{txm: txm, history: history}
}
