package retention

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

const (
	// fallbackInterval and fallbackBatch apply when a caller passes nothing
	// usable: time.NewTicker panics on a zero interval, and a zero batch would
	// prune nothing. Config supplies real values in production.
	fallbackInterval = 5 * time.Minute
	fallbackBatch    = 1000
)

// Pruner is the background worker that applies the retention window.
//
// History is bounded by server configuration only, on a timer, never by a
// client: the etcd Compact RPC only states that its caller will not read below
// a revision, and must not discard what other clients may still need. The
// timer decides only when to look; what goes is decided from the stored
// revision bounds, so a missed tick or a restart costs nothing — the next run
// covers everything that left the window in between.
type Pruner struct {
	svc      *Service
	retain   int64
	interval time.Duration
	batch    int
}

// NewPruner returns a worker keeping the newest retain revisions. retain of
// zero or less keeps the whole history, and Run then returns at once.
func NewPruner(svc *Service, retain int64, interval time.Duration, batch int) *Pruner {
	if interval <= 0 {
		interval = fallbackInterval
	}

	if batch <= 0 {
		batch = fallbackBatch
	}

	return &Pruner{svc: svc, retain: retain, interval: interval, batch: batch}
}

// Run prunes on every tick until ctx is cancelled. It is started as a
// goroutine at boot and stops when the process starts shutting down.
func (p *Pruner) Run(ctx context.Context) error {
	if p.retain <= 0 {
		return nil
	}

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("history pruner stopped: %w", ctx.Err())
		case <-ticker.C:
			p.prune(ctx)
		}
	}
}

// prune runs one pass and never propagates an error: a failed pass leaves the
// history resumable, and the next tick tries again.
func (p *Pruner) prune(ctx context.Context) {
	compacted, err := p.svc.Prune(ctx, p.retain, p.batch)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "history pruner: pass failed", slog.Any("error", err))
		}

		return
	}

	slog.DebugContext(ctx, "history pruner: pass done", slog.Int64("compacted", compacted))
}
