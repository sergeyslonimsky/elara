package config

import (
	"context"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/txevents"
)

// KVRangeOpts configures RangeQuery — the etcd-compatible gRPC API's Range
// RPC.
type KVRangeOpts struct {
	Limit    int64
	Revision int64 // > 0 reads the key space as it was at that revision.
	KeysOnly bool
}

// CurrentRevisionValue returns the current global etcd-compatible-API
// revision counter.
func (s *Service) CurrentRevisionValue(ctx context.Context) (int64, error) {
	rev, err := s.kv.CurrentRevisionValue(ctx)
	if err != nil {
		return 0, fmt.Errorf("current revision: %w", err)
	}

	return rev, nil
}

// RangeKVs returns the KV pairs in kr without fetching the current
// revision — for callers that only need the
// matched pairs (e.g. Txn's compare evaluation). Use RangeQuery instead when
// the current revision is actually needed (e.g. the Range RPC's response
// header) — fetching it is a second bbolt read transaction, wasted on the
// high-contention Txn-compare path otherwise.
//
// Deliberately NOT wrapped in txm.WithTx: doing so would force every call
// onto bbolt's single writable transaction, serializing reads that today
// run concurrently through the repo's own internal read-only transaction
// (plans/etcd-usecase-decoupling/plan.md Ш1's "оценить сериализацию" risk).
// Called from inside a future outer WithTx (e.g. an atomic Txn
// orchestration), the repo's own WithReadTx still joins that transaction
// correctly instead of opening a second one.
func (s *Service) RangeKVs(
	ctx context.Context,
	kr domain.KeyRange,
	opts KVRangeOpts,
) ([]*domain.KVPair, bool, error) {
	kvs, more, err := s.kv.RangeQuery(ctx, kr, opts.Limit, opts.Revision, opts.KeysOnly)
	if err != nil {
		return nil, false, fmt.Errorf("range query: %w", err)
	}

	return kvs, more, nil
}

// RangeQuery is RangeKVs plus the current revision, for the etcd-compatible
// gRPC API's Range RPC (whose response header needs it) and the ranges of a
// Txn.
//
// A read at a revision the store cannot answer fails as etcd's does: above the
// current revision with domain.ErrFutureRevision, below the compacted one with
// domain.ErrRevisionUnavailable. The bounds and the keys are read in one
// transaction, so a write or a compaction can never land between the check and
// the read; inside a Txn that transaction is the Txn's, so a failing range
// fails the whole Txn.
func (s *Service) RangeQuery(
	ctx context.Context,
	kr domain.KeyRange,
	opts KVRangeOpts,
) ([]*domain.KVPair, int64, bool, error) {
	var (
		kvs     []*domain.KVPair
		current int64
		more    bool
	)

	err := s.txm.WithReadTx(ctx, func(ctx context.Context) error {
		bounds, err := s.kv.RevisionBounds(ctx)
		if err != nil {
			return fmt.Errorf("revision bounds: %w", err)
		}

		if err := checkReadRevision(opts.Revision, bounds); err != nil {
			return err
		}

		kvs, more, err = s.RangeKVs(ctx, kr, opts)
		current = bounds.Current

		return err
	})
	if err != nil {
		return nil, 0, false, fmt.Errorf("range: %w", err)
	}

	return kvs, current, more, nil
}

// PutKey validates value against the namespace's attached JSON Schema (if
// any) and writes it at namespace/path — the etcd-compatible gRPC API's Put
// RPC, decoded into namespace/path by the handler (see domain.DecodeKey).
//
// Deliberately does NOT run content.Normalize or domain.ValidatePath: etcd
// values are opaque bytes (locks, leader-election payloads), not
// necessarily structured config content — running the ConnectRPC path's
// content pipeline here would silently reformat or reject values the etcd
// wire protocol has always accepted byte-for-byte (see plan's byte-fidelity
// risk). Schema validation is the one piece of ConnectRPC-path business
// logic this method deliberately brings over — see plan finding #1.
//
// lease is three-valued (domain.EffectiveLease): a non-nil zero detaches the
// key, a non-nil non-zero attaches it, and nil means ignore_lease — keep the
// existing attachment, which requires the key to already exist. Callers on the
// ordinary write path pass a pointer to zero, not nil.
func (s *Service) PutKey(
	ctx context.Context,
	namespace, path string,
	value []byte,
	lease domain.LeaseAssignment,
) (*domain.KVPair, int64, error) {
	format := domain.DetectFormatFromPath(path)

	if err := s.schemaValidator.Validate(ctx, namespace, path, string(value), format); err != nil {
		return nil, 0, fmt.Errorf("schema validation: %w", err)
	}

	outer, pending, owner := txevents.Install(ctx)

	var (
		prev   *domain.KVPair
		newRev int64
	)

	err := s.txm.WithTx(outer, func(ctx context.Context) error {
		if err := s.ensureLeaseAssignable(ctx, namespace, path, lease); err != nil {
			return err
		}

		if err := s.ensureNamespaceRegistered(ctx, namespace); err != nil {
			return err
		}

		p, rev, err := s.kv.PutKey(ctx, namespace, path, value, lease)
		prev = p
		newRev = rev

		if err != nil {
			return fmt.Errorf("put key: %w", err)
		}

		if err := s.moveLeaseClaim(ctx, namespace, path, prev, lease); err != nil {
			return err
		}

		cfg := kvPutConfig(namespace, path, value, format, p, rev)
		eventType := domain.EventTypeCreated
		if p != nil {
			eventType = domain.EventTypeUpdated
		}

		ev := domain.NewConfigWatchEvent(eventType, cfg)
		ev.PrevKV = p
		pending.AddWatchEvent(s.watcher.NotifyBatch, ev)

		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("put key tx: %w", err)
	}

	if owner {
		pending.Flush(ctx)
	}

	return prev, newRev, nil
}

// DeleteRangeKeys deletes the KV pairs in kr — the etcd-compatible gRPC
// API's DeleteRange RPC.
func (s *Service) DeleteRangeKeys(
	ctx context.Context,
	kr domain.KeyRange,
	returnPrev bool,
) ([]*domain.KVPair, int64, error) {
	return s.deleteAndNotify(ctx, "delete range keys", returnPrev,
		func(ctx context.Context) ([]*domain.KVPair, int64, error) {
			return s.kv.DeleteRangeKeys(ctx, kr, true)
		})
}

// DeleteKeys deletes an explicit set of keys in one revision and one watch
// batch, releasing each key's lease claim as it goes.
//
// This is the method a lease revoke calls, and the reason it exists on the
// config service rather than being assembled by the caller: the pending-events
// collector may only be flushed by whoever installed it (see kv_events.go), so
// an outside caller looping over DeleteRangeKeys would publish each deletion
// before its own transaction had committed.
func (s *Service) DeleteKeys(
	ctx context.Context,
	refs []domain.KeyRef,
	returnPrev bool,
) ([]*domain.KVPair, int64, error) {
	return s.deleteAndNotify(ctx, "delete keys", returnPrev,
		func(ctx context.Context) ([]*domain.KVPair, int64, error) {
			return s.kv.DeleteKeys(ctx, refs, true)
		})
}

// deleteAndNotify runs del in a transaction, releases the lease claims of the
// deleted keys and publishes one delete event per key after the outermost
// commit. op prefixes the errors.
//
// del must return the deleted pairs in full whatever returnPrev says: each
// event carries its pair as PrevKV, captured inside the transaction, for
// watchers that ask for prev_kv. Without returnPrev the caller gets the pairs
// stripped to key and lease, as the storage returns them then.
func (s *Service) deleteAndNotify(
	ctx context.Context,
	op string,
	returnPrev bool,
	del func(ctx context.Context) ([]*domain.KVPair, int64, error),
) ([]*domain.KVPair, int64, error) {
	outer, pending, owner := txevents.Install(ctx)

	var (
		deleted []*domain.KVPair
		newRev  int64
	)

	err := s.txm.WithTx(outer, func(ctx context.Context) error {
		d, rev, err := del(ctx)
		deleted = d
		newRev = rev

		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}

		if err := s.dropLeaseClaims(ctx, d); err != nil {
			return err
		}

		for _, kv := range d {
			ev := domain.NewDeleteWatchEvent(kv.Path, kv.Namespace, rev)
			ev.PrevKV = kv
			pending.AddWatchEvent(s.watcher.NotifyBatch, ev)
		}

		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("%s tx: %w", op, err)
	}

	if owner {
		pending.Flush(ctx)
	}

	if !returnPrev {
		deleted = withoutPrevValues(deleted)
	}

	return deleted, newRev, nil
}

// withoutPrevValues returns deleted reduced to what a delete reports when the
// caller did not ask for the previous pairs: the key and its lease.
func withoutPrevValues(deleted []*domain.KVPair) []*domain.KVPair {
	if len(deleted) == 0 {
		return deleted
	}

	out := make([]*domain.KVPair, len(deleted))

	for i, kv := range deleted {
		out[i] = &domain.KVPair{Namespace: kv.Namespace, Path: kv.Path, Lease: kv.Lease}
	}

	return out
}

// kvPutConfig builds the domain.Config that a KV write notifies with.
//
// Intentionally incomplete: ContentHash, Metadata and Locked are not populated.
// The etcd wire protocol's own response (mvccpb.KeyValue) never needs them, and
// the only consumer of this value is watch/webhook notification, which does not
// read those fields either.
func kvPutConfig(
	namespace, path string,
	value []byte,
	format domain.Format,
	prev *domain.KVPair,
	newRev int64,
) *domain.Config {
	cfg := &domain.Config{
		Path:      path,
		Namespace: namespace,
		Content:   string(value),
		Format:    format,
		Revision:  newRev,
		UpdatedAt: time.Now(),
	}

	if prev != nil {
		cfg.Version = prev.Version + 1
		cfg.CreateRevision = prev.CreateRevision

		return cfg
	}

	cfg.Version = 1
	cfg.CreateRevision = newRev
	cfg.CreatedAt = cfg.UpdatedAt

	return cfg
}

// checkReadRevision rejects a read at a revision outside bounds; 0 is the
// current revision and always readable. The compacted revision itself stays
// readable, as in etcd: compaction keeps the state at that revision.
func checkReadRevision(revision int64, bounds domain.RevisionBounds) error {
	switch {
	case revision > bounds.Current:
		return fmt.Errorf("revision %d, current %d: %w", revision, bounds.Current, domain.ErrFutureRevision)
	case revision > 0 && revision < bounds.Compacted:
		return fmt.Errorf("revision %d, compacted %d: %w", revision, bounds.Compacted, domain.ErrRevisionUnavailable)
	default:
		return nil
	}
}
