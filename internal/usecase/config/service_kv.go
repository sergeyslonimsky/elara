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
	// TotalCount asks RangeQuery for the number of keys in the whole range
	// even when the limit cut it short, which is what etcd's Range answers as
	// count. It costs a second walk of the range, so a caller that only pages
	// through it leaves it unset.
	TotalCount bool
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
//
// The result's Count is the number of keys in the range before the limit when
// opts.TotalCount is set or the limit cut nothing off; otherwise it is the
// number of keys returned. It is counted in the same transaction as the keys
// were read, so it always describes the same state.
func (s *Service) RangeQuery(
	ctx context.Context,
	kr domain.KeyRange,
	opts KVRangeOpts,
) (KVRangeResult, error) {
	var res KVRangeResult

	err := s.txm.WithReadTx(ctx, func(ctx context.Context) error {
		bounds, err := s.kv.RevisionBounds(ctx)
		if err != nil {
			return fmt.Errorf("revision bounds: %w", err)
		}

		if err := checkReadRevision(opts.Revision, bounds); err != nil {
			return err
		}

		res.KVs, res.More, err = s.RangeKVs(ctx, kr, opts)
		if err != nil {
			return err
		}

		res.Revision = bounds.Current
		res.Count = int64(len(res.KVs))

		if res.More && opts.TotalCount {
			res.Count, err = s.kv.CountRange(ctx, kr, opts.Revision)
			if err != nil {
				return fmt.Errorf("count range: %w", err)
			}
		}

		return nil
	})
	if err != nil {
		return KVRangeResult{}, fmt.Errorf("range: %w", err)
	}

	return res, nil
}

// PutKey validates op.Value against the namespace's attached JSON Schema (if
// any) and writes it at op.Namespace/op.Path — the etcd-compatible gRPC API's
// Put RPC, decoded into namespace/path by the handler (see domain.DecodeKey).
//
// Deliberately does NOT run content.Normalize or domain.ValidatePath: etcd
// values are opaque bytes (locks, leader-election payloads), not
// necessarily structured config content — running the ConnectRPC path's
// content pipeline here would silently reformat or reject values the etcd
// wire protocol has always accepted byte-for-byte (see plan's byte-fidelity
// risk). Schema validation is the one piece of ConnectRPC-path business
// logic this method deliberately brings over — see plan finding #1.
//
// op.Lease says which lease the key ends up on (see domain.LeaseAssignment).
// With op.IgnoreValue the key keeps its current value, read inside the same
// transaction as the write; a missing key fails with domain.ErrKeyNotFound, as
// etcd fails it. The schema is not checked again then: the value is the one
// already stored, and a schema attached since is enforced on the next write
// that changes it — rejecting a lease re-attachment over it would break the
// clients that use ignore_value for exactly that.
func (s *Service) PutKey(ctx context.Context, op KVPutOp) (*domain.KVPair, int64, error) {
	namespace, path, lease := op.Namespace, op.Path, op.Lease
	format := domain.DetectFormatFromPath(path)

	if !op.IgnoreValue {
		if err := s.schemaValidator.Validate(ctx, namespace, path, string(op.Value), format); err != nil {
			return nil, 0, fmt.Errorf("schema validation: %w", err)
		}
	}

	var (
		prev   *domain.KVPair
		newRev int64
	)

	err := s.events.WithTx(ctx, func(ctx context.Context) error {
		value, err := s.putValue(ctx, op)
		if err != nil {
			return err
		}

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

		cur := domain.KVPairAfterPut(p, domain.KeyRef{Namespace: namespace, Path: path}, value, lease.Resolve(p), rev)
		cfg := kvPutConfig(cur, format)
		eventType := domain.EventTypeCreated
		if p != nil {
			eventType = domain.EventTypeUpdated
		}

		ev := domain.NewConfigWatchEvent(eventType, cfg)
		ev.KV = cur
		ev.PrevKV = p
		txevents.AddWatchEvent(ctx, s.watcher.NotifyBatch, ev)

		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("put key tx: %w", err)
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
	var (
		deleted []*domain.KVPair
		newRev  int64
	)

	err := s.events.WithTx(ctx, func(ctx context.Context) error {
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
			txevents.AddWatchEvent(ctx, s.watcher.NotifyBatch, ev)
		}

		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("%s tx: %w", op, err)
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
func kvPutConfig(cur *domain.KVPair, format domain.Format) *domain.Config {
	cfg := &domain.Config{
		Path:           cur.Path,
		Namespace:      cur.Namespace,
		Content:        string(cur.Value),
		Format:         format,
		Revision:       cur.ModRevision,
		Version:        cur.Version,
		CreateRevision: cur.CreateRevision,
		UpdatedAt:      time.Now(),
	}

	if cur.Version == 1 {
		cfg.CreatedAt = cfg.UpdatedAt
	}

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

// putValue is the value op writes: op.Value, or with op.IgnoreValue the key's
// current one. Called inside the write's transaction, so the value read here is
// the one the write replaces.
func (s *Service) putValue(ctx context.Context, op KVPutOp) ([]byte, error) {
	if !op.IgnoreValue {
		return op.Value, nil
	}

	kr, err := domain.SingleKeyRange(domain.KeyRef{Namespace: op.Namespace, Path: op.Path})
	if err != nil {
		return nil, fmt.Errorf("ignore_value: %w", err)
	}

	kvs, _, err := s.kv.RangeQuery(ctx, kr, 1, 0, false)
	if err != nil {
		return nil, fmt.Errorf("ignore_value: read current value: %w", err)
	}

	if len(kvs) == 0 {
		return nil, fmt.Errorf("ignore_value %q: %w", op.Path, domain.ErrKeyNotFound)
	}

	return kvs[0].Value, nil
}
