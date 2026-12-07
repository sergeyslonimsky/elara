package retention

import (
	"context"
	"fmt"
)

// Prune keeps the newest retain revisions and discards the history below them,
// at most batch changelog entries per write transaction, and returns the
// compacted revision afterwards. retain of zero or less keeps everything.
//
// The compacted revision is raised first, in a transaction of its own, so
// reads and watches below the new boundary are refused before any history they
// would need starts to disappear. The deletion then runs in batches, each in
// its own transaction, so the single bbolt writer is never held for the whole
// prune and puts keep flowing in between. A crash between the two steps, or
// between batches, leaves the boundary stored and the deletion resumable: the
// next run picks it up where it stopped, even when the window has since grown
// past the history it would cover: the deletion always runs up to the stored
// boundary, which a larger window never lowers.
func (s *Service) Prune(ctx context.Context, retain int64, batch int) (int64, error) {
	if retain <= 0 {
		return 0, nil
	}

	bounds, err := s.history.RevisionBounds(ctx)
	if err != nil {
		return 0, fmt.Errorf("prune history: %w", err)
	}

	compacted := bounds.Compacted

	if upTo := bounds.Current - retain; upTo > compacted {
		err = s.txm.WithTx(ctx, func(ctx context.Context) error {
			var err error

			compacted, err = s.history.AdvanceCompactRevision(ctx, upTo)

			return err
		})
		if err != nil {
			return 0, fmt.Errorf("prune history: %w", err)
		}
	}

	if compacted < 1 {
		return compacted, nil
	}

	for done := false; !done; {
		if err := ctx.Err(); err != nil {
			return compacted, fmt.Errorf("prune history: %w", err)
		}

		err := s.txm.WithTx(ctx, func(ctx context.Context) error {
			var err error

			done, err = s.history.PruneHistory(ctx, compacted, batch)

			return err
		})
		if err != nil {
			return compacted, fmt.Errorf("prune history: %w", err)
		}
	}

	return compacted, nil
}
