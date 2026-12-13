package config

import (
	"time"

	coreconfig "github.com/eidon-go/core/config"
)

const (
	// defaultHistoryPruneInterval is how often the retention window is
	// applied. History only needs to stay roughly bounded, so a pass every few
	// minutes is plenty and keeps the pruner off the single writer.
	defaultHistoryPruneInterval = 5 * time.Minute

	// defaultHistoryPruneBatch caps the changelog entries one write transaction
	// prunes, so a large backlog cannot hold the single bbolt writer for an
	// unbounded stretch.
	defaultHistoryPruneBatch = 1000
)

// History bounds the stored revision history.
type History struct {
	// RetainRevisions is the number of newest revisions kept, the window of
	// etcd's revision-mode auto-compaction. Zero, the default, keeps the whole
	// history, as before retention existed.
	RetainRevisions int64
	PruneInterval   time.Duration
	PruneBatch      int
}

func newHistoryConfig(cfg *coreconfig.Config) History {
	return History{
		RetainRevisions: max(coreconfig.Get[int64](cfg, "history.retainRevisions"), 0),
		PruneInterval: durOrDefault(
			coreconfig.Get[time.Duration](cfg, "history.prune.interval"),
			defaultHistoryPruneInterval,
		),
		PruneBatch: intOrDefault(
			coreconfig.Get[int](cfg, "history.prune.batch"),
			defaultHistoryPruneBatch,
		),
	}
}
