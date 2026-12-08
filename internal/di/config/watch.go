package config

import (
	"time"

	"github.com/sergeyslonimsky/core/di"
)

// defaultWatchProgressNotifyInterval is etcd's own default for
// --experimental-watch-progress-notify-interval.
const defaultWatchProgressNotifyInterval = 10 * time.Minute

// Watch paces the etcd-compatible Watch API.
type Watch struct {
	// ProgressNotifyInterval is how often a watcher created with
	// progress_notify is told the current revision when no event reached it
	// in the last interval.
	ProgressNotifyInterval time.Duration
}

func newWatchConfig(cfg *di.Config) Watch {
	return Watch{
		ProgressNotifyInterval: durOrDefault(
			di.Get[time.Duration](cfg, "watch.progressNotify.interval"),
			defaultWatchProgressNotifyInterval,
		),
	}
}
