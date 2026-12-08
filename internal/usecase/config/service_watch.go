package config

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

type WatchInput struct {
	Namespace  string
	PathPrefix string
}

// WatchStream is an open config watch.
type WatchStream struct {
	// Events delivers the matching events in order. It is closed by Close, on
	// shutdown, or when the reader fell behind.
	Events <-chan domain.WatchEvent
	// Close ends the watch. Safe to call more than once.
	Close func()
	// Err, once Events is closed, returns domain.ErrWatchLagged if the reader
	// fell behind — events after the last one received were not delivered, so
	// whatever it built from them must be re-read — and nil otherwise.
	Err func() error
}

func (s *Service) Watch(
	ctx context.Context,
	in WatchInput,
) (WatchStream, error) {
	pathPrefix := in.PathPrefix
	if pathPrefix == "" {
		pathPrefix = "/"
	}

	events, closeFn, errFn := s.watcher.Subscribe(ctx, pathPrefix, in.Namespace)

	return WatchStream{Events: events, Close: closeFn, Err: errFn}, nil
}
