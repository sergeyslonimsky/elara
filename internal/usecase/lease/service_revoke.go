package lease

import (
	"context"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Revoke deletes a lease and every key attached to it, once authorize allows
// the keys it is about to delete.
//
// One transaction covers the lease record, both indexes, the authorization of
// the keys and their deletion, so a watcher never sees a lease's keys
// disappear while the lease still exists — or the reverse, which would leave
// keys nothing will ever delete — and a key attached by someone else after a
// separate check could not be deleted on a caller's behalf who may not write
// it. A refusal rolls the whole revoke back.
//
// The notification collector is installed here, around the transaction, not
// left to the config write path inside it. Whoever opens the outermost
// transaction has to own publication: the inner write would otherwise flush as
// soon as its own (flattened) call returned, which is before this transaction
// commits — and a watcher told of a delete it cannot yet read goes on waiting
// for an event that has already been sent.
func (s *Service) Revoke(ctx context.Context, id int64, authorize KeysAuthorizer) error {
	if authorize == nil {
		return fmt.Errorf("revoke lease %d: %w: no key authorizer", id, domain.ErrForbidden)
	}

	err := s.events.WithTx(ctx, func(ctx context.Context) error {
		return s.revokeTx(ctx, id, authorize)
	})
	if err != nil {
		return fmt.Errorf("revoke lease %d: %w", id, err)
	}

	return nil
}

// revokeTx is the body of a revoke, without its own transaction, so that the
// expiry sweep can reuse it per lease. A nil authorize is the sweep: the
// server revoking a lease that ran out, on nobody's behalf.
func (s *Service) revokeTx(ctx context.Context, id int64, authorize KeysAuthorizer) error {
	refs, err := s.leases.Revoke(ctx, id)
	if err != nil {
		if errors.Is(err, storage.ErrResourceNotFound) {
			return fmt.Errorf("lease %d: %w", id, domain.ErrLeaseNotFound)
		}

		return fmt.Errorf("drop lease: %w", err)
	}

	if authorize != nil {
		if err := authorize(ctx, refs); err != nil {
			return fmt.Errorf("authorize lease keys: %w", err)
		}
	}

	if len(refs) == 0 {
		return nil
	}

	if _, _, err := s.keys.DeleteKeys(ctx, refs, false); err != nil {
		return fmt.Errorf("delete lease keys: %w", err)
	}

	return nil
}
