package authretention

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

const (
	// fallbackInterval and fallbackBatch apply when a caller passes nothing
	// usable: time.NewTicker panics on a zero interval, and a zero batch would
	// purge nothing. Config supplies real values in production.
	fallbackInterval = time.Hour
	fallbackBatch    = 1000
)

// Config sets what the Purger keeps and how it paces itself.
type Config struct {
	// SessionGrace is how long an ended session is kept; zero keeps it.
	SessionGrace time.Duration
	// EventRetention is how long session and PAT events are kept; zero keeps
	// them.
	EventRetention time.Duration
	Interval       time.Duration
	Batch          int
}

// Purger is the background worker that applies the auth retention.
//
// The timer decides only when to look; what goes is decided from the stored
// timestamps and the instant of the pass, so a missed tick or a restart costs
// nothing — the next pass covers everything that aged out in between.
type Purger struct {
	svc *Service
	cfg Config
}

// NewPurger returns a worker applying cfg. With both retentions zero there is
// nothing to do, and Run then returns at once.
func NewPurger(svc *Service, cfg Config) *Purger {
	if cfg.Interval <= 0 {
		cfg.Interval = fallbackInterval
	}

	if cfg.Batch <= 0 {
		cfg.Batch = fallbackBatch
	}

	return &Purger{svc: svc, cfg: cfg}
}

// Run purges on every tick until ctx is cancelled. It is started as a
// goroutine at boot and stops when the process starts shutting down.
func (p *Purger) Run(ctx context.Context) error {
	if p.cfg.SessionGrace <= 0 && p.cfg.EventRetention <= 0 {
		return nil
	}

	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("auth retention purger stopped: %w", ctx.Err())
		case <-ticker.C:
			p.purge(ctx)
		}
	}
}

// purge runs one pass and never propagates an error: a failed pass leaves the
// rows it did not reach in place, and the next tick tries again.
func (p *Purger) purge(ctx context.Context) {
	res, err := p.svc.Purge(ctx, PurgeInput{
		Now:            time.Now(),
		SessionGrace:   p.cfg.SessionGrace,
		EventRetention: p.cfg.EventRetention,
		Batch:          p.cfg.Batch,
	})
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "auth retention purger: pass failed",
				slog.Any("error", err),
				slog.Int("sessions", res.Sessions),
				slog.Int("session_events", res.SessionEvents),
				slog.Int("pat_events", res.PATEvents),
			)
		}

		return
	}

	slog.DebugContext(ctx, "auth retention purger: pass done",
		slog.Int("sessions", res.Sessions),
		slog.Int("session_events", res.SessionEvents),
		slog.Int("pat_events", res.PATEvents),
	)
}
