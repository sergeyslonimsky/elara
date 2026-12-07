package config

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// Compact answers an etcd Compact request for revision and returns the
// current revision. It validates the revision as etcd does — above the current
// one fails with domain.ErrFutureRevision, at or below the compacted one with
// domain.ErrRevisionUnavailable — and changes nothing.
//
// History is bounded by server configuration alone (see usecase/retention): a
// client's Compact states only that this client will not read below revision,
// and other clients may still need what lies there. So nothing is deleted and
// the compacted revision does not move; reads below revision keep succeeding
// until the retention window passes it. Both bounds come from one read, so a
// concurrent write or prune cannot split them.
func (s *Service) Compact(ctx context.Context, revision int64) (int64, error) {
	bounds, err := s.kv.RevisionBounds(ctx)
	if err != nil {
		return 0, fmt.Errorf("compact: %w", err)
	}

	// A stored 0 means nothing was ever compacted, where etcd starts from -1:
	// compacting at 0 then succeeds there too.
	compacted := bounds.Compacted
	if compacted == 0 {
		compacted = -1
	}

	switch {
	case revision > bounds.Current:
		return 0, fmt.Errorf("compact at %d, current %d: %w", revision, bounds.Current, domain.ErrFutureRevision)
	case revision <= compacted:
		return 0, fmt.Errorf(
			"compact at %d, compacted %d: %w",
			revision,
			bounds.Compacted,
			domain.ErrRevisionUnavailable,
		)
	}

	return bounds.Current, nil
}
