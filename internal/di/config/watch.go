package config

import (
	"time"

	coreconfig "github.com/eidon-go/core/config"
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

func newWatchConfig(cfg *coreconfig.Config) Watch {
	return Watch{
		ProgressNotifyInterval: durOrDefault(
			coreconfig.Get[time.Duration](cfg, "watch.progressNotify.interval"),
			defaultWatchProgressNotifyInterval,
		),
	}
}
