package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// CurrentRevisionValue returns the current global revision counter.
func (r *Repository) CurrentRevisionValue(ctx context.Context) (int64, error) {
	return r.CurrentRevision(ctx)
}

// RangeQuery returns the key-value pairs in kr: the single key, everything
// from its start on when it is unbounded, or [start, end) otherwise.
//
// revision 0 reads the current state. revision > 0 reads the key space as it
// was at that revision, from the revision records: keys deleted since are
// found, keys created since are not, and every field is the one the key had
// then. It does not check revision against the store's bounds; the caller
// does, in the same transaction.
func (r *Repository) RangeQuery(
	ctx context.Context,
	kr domain.KeyRange,
	limit int64,
	revision int64,
	keysOnly bool,
) ([]*domain.KVPair, bool, error) {
	if !kr.IsValid() {
		return nil, false, fmt.Errorf("range query: %w", domain.ErrInvalidKeyRange)
	}

	out := rangeCollector{limit: limit}

	err := r.dbm.WithReadTx(ctx, func(ctx context.Context) error {
		q := r.dbm.GetQuerier(ctx)
		if revision > 0 {
			return walkRangeAtRevision(q, kr, revision, keysOnly, out.add)
		}

		return walkCurrentRange(q, kr, keysOnly, out.add)
	})
	if err != nil {
		return nil, false, fmt.Errorf("range query: %w", err)
	}

	return out.kvs, out.more, nil
}

// CountRange returns how many keys kr holds, at revision when it is > 0 and
// currently otherwise — the count RangeQuery would collect without a limit,
// without reading a single value. Like RangeQuery it does not check revision
// against the store's bounds.
func (r *Repository) CountRange(ctx context.Context, kr domain.KeyRange, revision int64) (int64, error) {
	if !kr.IsValid() {
		return 0, fmt.Errorf("count range: %w", domain.ErrInvalidKeyRange)
	}

	var count int64

	err := r.dbm.WithReadTx(ctx, func(ctx context.Context) error {
		q := r.dbm.GetQuerier(ctx)
		if revision > 0 {
			return walkRangeAtRevision(q, kr, revision, true, func(*domain.KVPair) bool {
				count++

				return false
			})
		}

		// Every meta entry is a live key, so the current count needs neither
		// the meta value nor the content.
		return walkRange(q.Bucket(bucketMeta).Cursor(), kr, func(_, _ []byte, _ domain.KeyRef) (bool, error) {
			count++

			return false, nil
		})
	})
	if err != nil {
		return 0, fmt.Errorf("count range: %w", err)
	}

	return count, nil
}

// WalkKVs calls visit with every key-value pair of the current revision, in
// etcd key order — the pairs RangeQuery answers for the whole key space —
// without collecting them, so the key space is never held in memory at once.
// The pair, Value included, is valid only during the call: Value points into
// the database and must be copied to be kept. An error from visit stops the
// walk and is returned.
func (r *Repository) WalkKVs(ctx context.Context, visit func(kv *domain.KVPair) error) error {
	all, err := domain.NewKeyRange(nil, nil)
	if err != nil {
		return fmt.Errorf("walk kvs: %w", err)
	}

	err = r.dbm.WithReadTx(ctx, func(ctx context.Context) error {
		q := r.dbm.GetQuerier(ctx)
		content := q.Bucket(bucketContent)
		codec := bbolt.JSONCodec[internal.ConfigMeta]{}

		return walkRange(q.Bucket(bucketMeta).Cursor(), all, func(k, v []byte, ref domain.KeyRef) (bool, error) {
			var m internal.ConfigMeta
			if err := codec.Unmarshal(v, &m); err != nil {
				return true, fmt.Errorf("unmarshal meta: %w", err)
			}

			err := visit(&domain.KVPair{
				Namespace:      ref.Namespace,
				Path:           ref.Path,
				Value:          content.Get(k),
				CreateRevision: m.CreateRevision,
				ModRevision:    m.Revision,
				Version:        m.Version,
				Lease:          m.Lease,
			})

			return err != nil, err
		})
	})
	if err != nil {
		return fmt.Errorf("walk kvs: %w", err)
	}

	return nil
}

// rangeCollector gathers a range's pairs up to its limit.
type rangeCollector struct {
	limit int64
	kvs   []*domain.KVPair
	more  bool
}

// add keeps kv and reports whether the walk should stop. Walks run in etcd key
// order, so the first limit pairs are the ones etcd would answer with; one more
// existing key means more.
func (c *rangeCollector) add(kv *domain.KVPair) bool {
	if c.limit > 0 && int64(len(c.kvs)) >= c.limit {
		c.more = true

		return true
	}

	c.kvs = append(c.kvs, kv)

	return false
}

// walkCurrentRange calls emit with the current pairs of kr, from meta and
// content, until emit returns true.
func walkCurrentRange(
	q bbolt.Querier,
	kr domain.KeyRange,
	keysOnly bool,
	emit func(kv *domain.KVPair) bool,
) error {
	content := q.Bucket(bucketContent)
	codec := bbolt.JSONCodec[internal.ConfigMeta]{}

	return walkRange(q.Bucket(bucketMeta).Cursor(), kr, func(k, v []byte, ref domain.KeyRef) (bool, error) {
		var m internal.ConfigMeta
		if err := codec.Unmarshal(v, &m); err != nil {
			return true, fmt.Errorf("unmarshal meta: %w", err)
		}

		kv := &domain.KVPair{
			Namespace:      ref.Namespace,
			Path:           ref.Path,
			CreateRevision: m.CreateRevision,
			ModRevision:    m.Revision,
			Version:        m.Version,
			Lease:          m.Lease,
		}

		if !keysOnly {
			raw := content.Get(k)
			kv.Value = make([]byte, len(raw))
			copy(kv.Value, raw)
		}

		return emit(kv), nil
	})
}

// lookupHistoryAtRevision reads the value-only `history` rows written before
// revision records existed: the last row of (namespace, path) at or before
// revision, with the revision it was written at.
func lookupHistoryAtRevision(history bbolt.Bucket, namespace, path string, revision int64) ([]byte, int64, bool) {
	seekKey := historyKey(namespace, path, revision)

	c := history.Cursor()
	k, v := c.Seek(seekKey)

	prefix := keyenc.HistoryPrefix(namespace, path)

	if k == nil || !bytes.HasPrefix(k, prefix) {
		k, v = c.Prev()
	} else if !bytes.Equal(k, seekKey) {
		k, v = c.Prev()
	}

	// Rows of a path that extends this one with a NUL byte share the prefix;
	// only a row exactly one revision longer than it is this path's.
	for k != nil && bytes.HasPrefix(k, prefix) && len(k) != len(prefix)+keyenc.RevisionSize {
		k, v = c.Prev()
	}

	if k == nil || !bytes.HasPrefix(k, prefix) {
		return nil, 0, false
	}

	out := make([]byte, len(v))
	copy(out, v)

	return out, keyenc.ParseRevision(k[len(prefix):]), true
}

// existingKeyInfo holds the pre-existing state of a key being upserted.
type existingKeyInfo struct {
	meta          internal.ConfigMeta
	prevValueCopy []byte
}

func resolveExistingKey(q bbolt.Querier, key []byte) (existingKeyInfo, bool, error) {
	m, err := bbolt.Get[internal.ConfigMeta](q, bucketMeta, key)
	if errors.Is(err, bbolt.ErrNotFound) {
		return existingKeyInfo{}, false, nil
	}
	if err != nil {
		return existingKeyInfo{}, false, fmt.Errorf("unmarshal existing meta: %w", err)
	}

	var prevValueCopy []byte
	if prevVal := q.Bucket(bucketContent).Get(key); prevVal != nil {
		prevValueCopy = make([]byte, len(prevVal))
		copy(prevValueCopy, prevVal)
	}

	return existingKeyInfo{meta: m, prevValueCopy: prevValueCopy}, true, nil
}

// buildPutMeta constructs the new ConfigMeta for a Put that leaves the key as
// cur (see domain.KVPairAfterPut). When the key already existed, the metadata
// etcd does not know about (creation time, Elara metadata, lock) is carried
// forward.
func buildPutMeta(
	cur *domain.KVPair,
	existing existingKeyInfo,
	found bool,
) (internal.ConfigMeta, domain.EventType) {
	now := time.Now()
	newMeta := internal.ConfigMeta{
		ContentHash:    computeHash(cur.Value),
		Format:         string(domain.DetectFormatFromPath(cur.Path)),
		Revision:       cur.ModRevision,
		Version:        cur.Version,
		CreateRevision: cur.CreateRevision,
		Lease:          cur.Lease,
		UpdatedAt:      now,
	}

	if found {
		newMeta.CreatedAt = existing.meta.CreatedAt
		newMeta.Metadata = existing.meta.Metadata
		newMeta.Locked = existing.meta.Locked

		return newMeta, domain.EventTypeUpdated
	}

	newMeta.CreatedAt = now

	return newMeta, domain.EventTypeCreated
}

// PutKey creates or updates a key in etcd semantics. Returns the previous KV
// (if it existed) and the new revision. Always upserts — etcd Put has no
// version check.
//
// lease's zero value means "no lease" (see domain.LeaseAssignment), so an
// ordinary write passes it empty. This method stays deliberately dumb about it:
// verifying that the lease exists and is live, and maintaining the lease-to-keys
// index, belong to the usecase that owns the transaction.
func (r *Repository) PutKey(
	ctx context.Context,
	namespace, path string,
	value []byte,
	lease domain.LeaseAssignment,
) (*domain.KVPair, int64, error) {
	var (
		prev   *domain.KVPair
		newRev int64
	)

	err := r.dbm.WithTx(ctx, func(ctx context.Context) error {
		p, rev, err := putKeyTx(ctx, r.dbm.GetQuerier(ctx), namespace, path, value, lease)
		prev = p
		newRev = rev

		return err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("put key: %w", err)
	}

	return prev, newRev, nil
}

func putKeyTx(
	ctx context.Context,
	q bbolt.Querier,
	namespace, path string,
	value []byte,
	lease domain.LeaseAssignment,
) (*domain.KVPair, int64, error) {
	key := configKey(namespace, path)

	existing, found, err := resolveExistingKey(q, key)
	if err != nil {
		return nil, 0, err
	}

	if err := validateNamespaceUnlocked(q, namespace); err != nil {
		return nil, 0, err
	}

	if err := checkPutAllowed(existing, found, path); err != nil {
		return nil, 0, err
	}

	rev, err := allocateRevision(ctx, q)
	if err != nil {
		return nil, 0, err
	}

	ref := domain.KeyRef{Namespace: namespace, Path: path}
	prev := buildPrevKV(existing, found, namespace, path)
	cur := domain.KVPairAfterPut(prev, ref, value, lease.Resolve(prev), rev.Main)
	newMeta, eventType := buildPutMeta(cur, existing, found)

	if err := q.Bucket(bucketContent).Put(key, value); err != nil {
		return nil, 0, fmt.Errorf("put content: %w", err)
	}

	if err := bbolt.Put(q, bucketMeta, key, newMeta); err != nil {
		return nil, 0, fmt.Errorf("put meta: %w", err)
	}

	err = appendRevisionRecord(q, domain.RevisionRecord{
		Key:       ref,
		Rev:       rev,
		Value:     cur.Value,
		Version:   cur.Version,
		CreateRev: cur.CreateRevision,
		Lease:     cur.Lease,
	})
	if err != nil {
		return nil, 0, err
	}

	if err := writeChangelog(q, rev, eventType, path, namespace, newMeta.Version); err != nil {
		return nil, 0, err
	}

	return prev, rev.Main, nil
}

// deleteTarget holds a key copy and its associated KVPair snapshot collected
// during the first (read-only) scan of a delete range.
type deleteTarget struct {
	key []byte
	kv  *domain.KVPair
}

func collectDeleteTargets(
	q bbolt.Querier,
	kr domain.KeyRange,
	returnPrev bool,
) ([]deleteTarget, error) {
	content := q.Bucket(bucketContent)
	codec := bbolt.JSONCodec[internal.ConfigMeta]{}

	var targets []deleteTarget

	// A range can span namespaces, so the start namespace checked by the
	// caller is not the only one that can be locked. Keys arrive grouped by
	// namespace, so each namespace is checked once, on its first key.
	checkedNS := ""

	err := walkRange(q.Bucket(bucketMeta).Cursor(), kr, func(k, v []byte, ref domain.KeyRef) (bool, error) {
		if ref.Namespace != checkedNS {
			if err := validateNamespaceUnlocked(q, ref.Namespace); err != nil {
				return true, fmt.Errorf("delete range: %w", err)
			}

			checkedNS = ref.Namespace
		}

		var m internal.ConfigMeta
		if err := codec.Unmarshal(v, &m); err != nil {
			return true, fmt.Errorf("unmarshal meta: %w", err)
		}

		if m.Locked {
			return true, fmt.Errorf("delete range: %w", domain.NewLockedError(ref.Path))
		}

		// Always carried, regardless of returnPrev: the caller needs it to drop
		// the lease's claim on a key it just deleted, not only to answer prev_kv.
		kv := &domain.KVPair{Namespace: ref.Namespace, Path: ref.Path, Lease: m.Lease}

		if returnPrev {
			kv.CreateRevision = m.CreateRevision
			kv.ModRevision = m.Revision
			kv.Version = m.Version

			if val := content.Get(k); val != nil {
				kv.Value = make([]byte, len(val))
				copy(kv.Value, val)
			}
		}

		targets = append(targets, deleteTarget{key: bytes.Clone(k), kv: kv})

		return false, nil
	})
	if err != nil {
		return nil, err
	}

	return targets, nil
}

// DeleteRangeKeys deletes keys in range and returns deleted KVPairs and the
// new revision.
func (r *Repository) DeleteRangeKeys(
	ctx context.Context,
	kr domain.KeyRange,
	returnPrev bool,
) ([]*domain.KVPair, int64, error) {
	var (
		deleted []*domain.KVPair
		newRev  int64
	)

	if !kr.IsValid() {
		return nil, 0, fmt.Errorf("delete range keys: %w", domain.ErrInvalidKeyRange)
	}

	err := r.dbm.WithTx(ctx, func(ctx context.Context) error {
		kvs, rev, err := deleteRangeKeysTx(ctx, r.dbm.GetQuerier(ctx), kr, returnPrev)
		deleted = kvs
		newRev = rev

		return err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("delete range keys: %w", err)
	}

	return deleted, newRev, nil
}

func deleteRangeKeysTx(
	ctx context.Context,
	q bbolt.Querier,
	kr domain.KeyRange,
	returnPrev bool,
) ([]*domain.KVPair, int64, error) {
	// A range confined to a locked namespace is refused even when it holds no
	// key, as a delete in that namespace always was. Any other range is
	// checked per namespace it actually touches (collectDeleteTargets): its
	// decoded start may name a namespace it holds no key of — a bare "/ns"
	// start reaching only "/ns-x/…" — whose lock must not refuse it.
	if ns, confined := kr.Namespace(); confined {
		if err := validateNamespaceUnlocked(q, ns); err != nil {
			return nil, 0, err
		}
	}

	targets, err := collectDeleteTargets(q, kr, returnPrev)
	if err != nil {
		return nil, 0, err
	}

	if len(targets) == 0 {
		return nil, 0, nil
	}

	return applyDeletes(ctx, q, targets)
}

// DeleteKeys deletes an explicit set of keys in a single revision and returns
// the deleted KVPairs with that revision.
//
// Distinct from DeleteRangeKeys because the keys a lease holds are an arbitrary
// set rather than a contiguous range, and etcd removes all of a lease's keys in
// one revision. A loop over DeleteRangeKeys would allocate a revision per key
// and emit a separate watch batch for each — observable, and wrong for clients
// that reason about revisions.
//
// A key that is already gone is skipped rather than reported: the expiry sweep
// can race a client that deleted the key itself.
func (r *Repository) DeleteKeys(
	ctx context.Context,
	refs []domain.KeyRef,
	returnPrev bool,
) ([]*domain.KVPair, int64, error) {
	var (
		deleted []*domain.KVPair
		newRev  int64
	)

	err := r.dbm.WithTx(ctx, func(ctx context.Context) error {
		kvs, rev, err := deleteKeysTx(ctx, r.dbm.GetQuerier(ctx), refs, returnPrev)
		deleted = kvs
		newRev = rev

		return err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("delete keys: %w", err)
	}

	return deleted, newRev, nil
}

func deleteKeysTx(
	ctx context.Context,
	q bbolt.Querier,
	refs []domain.KeyRef,
	returnPrev bool,
) ([]*domain.KVPair, int64, error) {
	targets, err := collectKeyTargets(q, refs, returnPrev)
	if err != nil {
		return nil, 0, err
	}

	if len(targets) == 0 {
		return nil, 0, nil
	}

	return applyDeletes(ctx, q, targets)
}

// collectKeyTargets resolves an explicit key set into delete targets, skipping
// keys that no longer exist. Each namespace is checked for a lock once, however
// many of its keys the set contains.
func collectKeyTargets(
	q bbolt.Querier,
	refs []domain.KeyRef,
	returnPrev bool,
) ([]deleteTarget, error) {
	content := q.Bucket(bucketContent)
	checkedNS := make(map[string]struct{}, 1)

	var targets []deleteTarget

	for _, ref := range refs {
		if _, done := checkedNS[ref.Namespace]; !done {
			if err := validateNamespaceUnlocked(q, ref.Namespace); err != nil {
				return nil, err
			}

			checkedNS[ref.Namespace] = struct{}{}
		}

		key := configKey(ref.Namespace, ref.Path)

		m, err := bbolt.Get[internal.ConfigMeta](q, bucketMeta, key)
		if errors.Is(err, bbolt.ErrNotFound) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("unmarshal meta: %w", err)
		}

		if m.Locked {
			return nil, fmt.Errorf("delete keys: %w", domain.NewLockedError(ref.Path))
		}

		kv := &domain.KVPair{Namespace: ref.Namespace, Path: ref.Path, Lease: m.Lease}

		if returnPrev {
			kv.CreateRevision = m.CreateRevision
			kv.ModRevision = m.Revision
			kv.Version = m.Version

			if val := content.Get(key); val != nil {
				kv.Value = make([]byte, len(val))
				copy(kv.Value, val)
			}
		}

		targets = append(targets, deleteTarget{key: key, kv: kv})
	}

	return targets, nil
}

// applyDeletes removes every target's content and meta and appends one
// tombstone record and one changelog entry per key, and returns the deleted
// pairs with the revision they were deleted at. All keys share the
// transaction's main revision; each takes its own sub-revision, so every
// deletion keeps its own records. Shared by the range and explicit-set delete
// paths so both emit the same records.
func applyDeletes(
	ctx context.Context,
	q bbolt.Querier,
	targets []deleteTarget,
) ([]*domain.KVPair, int64, error) {
	content := q.Bucket(bucketContent)
	metaBkt := q.Bucket(bucketMeta)
	kvs := make([]*domain.KVPair, 0, len(targets))

	var main int64

	for _, t := range targets {
		rev, err := allocateRevision(ctx, q)
		if err != nil {
			return nil, 0, err
		}

		main = rev.Main

		if err := content.Delete(t.key); err != nil {
			return nil, 0, fmt.Errorf("delete content: %w", err)
		}

		if err := metaBkt.Delete(t.key); err != nil {
			return nil, 0, fmt.Errorf("delete meta: %w", err)
		}

		if err := writeTombstone(q, domain.KeyRef{Namespace: t.kv.Namespace, Path: t.kv.Path}, rev); err != nil {
			return nil, 0, err
		}

		if err := writeChangelog(q, rev, domain.EventTypeDeleted, t.kv.Path, t.kv.Namespace, 0); err != nil {
			return nil, 0, err
		}

		kvs = append(kvs, t.kv)
	}

	return kvs, main, nil
}

func buildPrevKV(existing existingKeyInfo, found bool, namespace, path string) *domain.KVPair {
	if !found {
		return nil
	}

	return &domain.KVPair{
		Namespace:      namespace,
		Path:           path,
		Value:          existing.prevValueCopy,
		CreateRevision: existing.meta.CreateRevision,
		ModRevision:    existing.meta.Revision,
		Version:        existing.meta.Version,
		Lease:          existing.meta.Lease,
	}
}

func checkPutAllowed(existing existingKeyInfo, found bool, path string) error {
	if found && existing.meta.Locked {
		return fmt.Errorf("put: %w", domain.NewLockedError(path))
	}

	return nil
}
