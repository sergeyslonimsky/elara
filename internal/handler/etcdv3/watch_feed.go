package etcdv3

import (
	"sync"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// liveFeed is one publisher subscription as a watcher reads it: the revisions,
// and, once the channel is closed, whether it was closed because the watcher
// fell behind (domain.ErrWatchLagged).
type liveFeed struct {
	events <-chan []domain.WatchEvent
	lagged func() error
}

// liveSubscription holds the release of a watcher's current publisher
// subscription.
//
// A watcher that falls behind subscribes again from its own goroutine, while
// the stream goroutine may release the watcher at any moment; the two meet
// here. Once closed it stays closed: a subscription offered after that is
// refused, and its owner releases it.
type liveSubscription struct {
	mu       sync.Mutex
	release  func()
	released bool
}

// replace makes release the current subscription's, releasing the previous
// one. If the subscription was already closed it releases release instead and
// reports false: the watch is over.
func (s *liveSubscription) replace(release func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.released {
		release()

		return false
	}

	previous := s.release
	s.release = release

	if previous != nil {
		previous()
	}

	return true
}

// close releases the current subscription. Idempotent.
func (s *liveSubscription) close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.released {
		return
	}

	s.released = true

	if s.release != nil {
		s.release()
	}
}
