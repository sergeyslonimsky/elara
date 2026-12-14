package config

import (
	"time"

	coreconfig "github.com/eidon-go/core/config"
)

const (
	// defaultWatchProgressNotifyInterval is etcd's own default for
	// --experimental-watch-progress-notify-interval.
	defaultWatchProgressNotifyInterval = 10 * time.Minute

	// defaultWatchFragmentBytes is the size at which etcd fragments a watch
	// response by default: its --max-request-bytes default (1.5 MiB) plus the
	// 512 KiB it allows for gRPC overhead.
	defaultWatchFragmentBytes = 2 << 20
)

// Watch paces the etcd-compatible Watch API.
type Watch struct {
	// ProgressNotifyInterval is how often a watcher created with
	// progress_notify is told the current revision when no event reached it
	// in the last interval.
	ProgressNotifyInterval time.Duration
	// FragmentBytes is the size at which a response to a watcher created with
	// fragment is split into fragment responses.
	FragmentBytes int
}

func newWatchConfig(cfg *coreconfig.Config) Watch {
	return Watch{
		ProgressNotifyInterval: durOrDefault(
			coreconfig.Get[time.Duration](cfg, "watch.progressNotify.interval"),
			defaultWatchProgressNotifyInterval,
		),
		FragmentBytes: intOrDefault(
			coreconfig.Get[int](cfg, "watch.fragment.bytes"),
			defaultWatchFragmentBytes,
		),
	}
}
