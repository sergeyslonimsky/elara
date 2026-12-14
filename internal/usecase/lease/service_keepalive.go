package lease

import (
	"context"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// KeepAlive extends a lease by a full TTL from now and returns it with the
// extension applied.
//
// The returned lease is what the client is promised; the store may hold an older
// expiry. Persisting every renewal would mean a write transaction on every ping —
// KeepAlive arrives roughly every TTL/3 per session — so the write happens only
// once the drift is worth it (domain.Lease.NeedsCheckpoint). The gap is bounded
// by the threshold, and the cost is that an abrupt restart can expire a lease up
// to that much earlier than promised.
//
// Renewing an already-expired lease is refused rather than quietly resurrecting
// it: the expiry sweep may have deleted its keys already, and a lease whose keys
// are gone is not the lease the client thinks it is holding.
//
// authorize is asked about the keys the lease holds before it is renewed:
// renewing keeps those keys alive, so it needs the right to write them. The
// keys and the lease are read from one snapshot. A key attached after it is
// checked on the next renewal, which arrives within a third of the TTL.
func (s *Service) KeepAlive(ctx context.Context, id int64, authorize KeysAuthorizer) (*domain.Lease, error) {
	if authorize == nil {
		return nil, fmt.Errorf("keepalive lease %d: %w: no key authorizer", id, domain.ErrForbidden)
	}

	l, refs, err := s.loadWithKeys(ctx, id)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	if err := l.EnsureLive(now); err != nil {
		return nil, fmt.Errorf("keepalive lease %d: %w", id, err)
	}

	if err := authorize(ctx, refs); err != nil {
		return nil, fmt.Errorf("keepalive lease %d: authorize lease keys: %w", id, err)
	}

	renewed := l.RenewedExpiry(now)

	if l.NeedsCheckpoint(renewed, s.cfg.CheckpointThreshold) {
		err := s.txm.WithTx(ctx, func(ctx context.Context) error {
			if err := s.leases.Renew(ctx, id, renewed); err != nil {
				return fmt.Errorf("renew lease: %w", err)
			}

			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("keepalive lease tx: %w", err)
		}
	}

	extended := *l
	extended.ExpiresAt = renewed

	return &extended, nil
}
