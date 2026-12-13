package authretention

import (
	"context"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/storage"
)

type PurgeInput struct {
	// Now is the instant the cutoffs are measured from.
	Now time.Time
	// SessionGrace is how long a session is kept after it expired or was
	// revoked. Zero or less keeps ended sessions.
	SessionGrace time.Duration
	// EventRetention is how long session and PAT events are kept. Zero or
	// less keeps them.
	EventRetention time.Duration
	// Batch caps the rows one write transaction examines.
	Batch int
}

// PurgeResult counts the rows one Purge deleted.
type PurgeResult struct {
	Sessions      int
	SessionEvents int
	PATEvents     int
}

// Purge deletes the sessions that ended more than SessionGrace before Now and
// the session and PAT events recorded more than EventRetention before it.
//
// Each bucket is walked once, in key order, Batch rows per write transaction,
// so a large backlog never holds the single bbolt writer for long and other
// writes get in between batches. The walk resumes after the last key a batch
// examined rather than rescanning, which bounds the whole pass to one read of
// each bucket. Nothing is remembered between calls: a pass cut short by an
// error or a cancelled ctx leaves every row it did not reach for the next one.
//
// Deleting writes no events. A session that simply ran out was never logged as
// ending, and its removal is housekeeping, not an action on it.
func (s *Service) Purge(ctx context.Context, in PurgeInput) (PurgeResult, error) {
	var (
		res PurgeResult
		err error
	)

	if in.SessionGrace > 0 {
		res.Sessions, err = s.purge(ctx, s.sessions, in.Now.Add(-in.SessionGrace), in.Batch)
		if err != nil {
			return res, fmt.Errorf("purge sessions: %w", err)
		}
	}

	if in.EventRetention <= 0 {
		return res, nil
	}

	cutoff := in.Now.Add(-in.EventRetention)

	res.SessionEvents, err = s.purge(ctx, s.sessionEvents, cutoff, in.Batch)
	if err != nil {
		return res, fmt.Errorf("purge session events: %w", err)
	}

	res.PATEvents, err = s.purge(ctx, s.patEvents, cutoff, in.Batch)
	if err != nil {
		return res, fmt.Errorf("purge pat events: %w", err)
	}

	return res, nil
}

// purge walks one bucket to its end, a batch per transaction, checking ctx
// between batches, and returns how many rows it deleted.
func (s *Service) purge(ctx context.Context, p purger, cutoff time.Time, limit int) (int, error) {
	var (
		deleted int
		after   string
	)

	for {
		if err := ctx.Err(); err != nil {
			return deleted, fmt.Errorf("purge interrupted: %w", err)
		}

		var batch storage.PurgeBatch

		err := s.txm.WithTx(ctx, func(ctx context.Context) error {
			var err error

			batch, err = p.PurgeBefore(ctx, cutoff, after, limit)

			return err
		})
		if err != nil {
			return deleted, fmt.Errorf("purge batch: %w", err)
		}

		deleted += batch.Deleted

		if batch.Next == "" {
			return deleted, nil
		}

		after = batch.Next
	}
}
