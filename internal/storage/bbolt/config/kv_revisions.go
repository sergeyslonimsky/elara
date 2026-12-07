package config

import (
	"bytes"
	"context"
	"fmt"
	"math"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// ListKeyRevisions returns every revision record of (namespace, path), oldest
// first: one per change since the key's records began, tombstones included.
func (r *Repository) ListKeyRevisions(
	ctx context.Context,
	namespace, path string,
) ([]*domain.RevisionRecord, error) {
	var records []*domain.RevisionRecord

	err := r.dbm.WithReadTx(ctx, func(ctx context.Context) error {
		c := r.dbm.GetQuerier(ctx).Bucket(bucketKVRevisions).Cursor()
		prefix := historyPrefix(namespace, path)

		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			if !isRevisionRecordOf(k, prefix) {
				continue
			}

			rec, err := decodeRevisionRecord(k, v, prefix, namespace, path)
			if err != nil {
				return err
			}

			records = append(records, rec)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list key revisions: %w", err)
	}

	return records, nil
}

// RevisionBounds returns the current and the compacted main revision, read in
// one transaction so the pair is consistent. It joins the transaction in ctx
// when there is one.
func (r *Repository) RevisionBounds(ctx context.Context) (domain.RevisionBounds, error) {
	var bounds domain.RevisionBounds

	err := r.dbm.WithReadTx(ctx, func(ctx context.Context) error {
		sys := r.dbm.GetQuerier(ctx).Bucket(bucketSys)
		bounds = domain.RevisionBounds{
			Current:   parseRevision(sys.Get([]byte(sysRevisionKeyName))),
			Compacted: parseRevision(sys.Get([]byte(sysCompactRevisionKeyName))),
		}

		return nil
	})
	if err != nil {
		return domain.RevisionBounds{}, fmt.Errorf("get revision bounds: %w", err)
	}

	return bounds, nil
}

// appendRevisionRecord writes rec as its key's newest record, linking it to the
// record before it. q must be a write transaction's Querier: the link is found
// with a cursor, which sees the records this transaction already wrote, so a
// key changed twice in one transaction links its second record to its first.
func appendRevisionRecord(q bbolt.Querier, rec domain.RevisionRecord) error {
	bkt := q.Bucket(bucketKVRevisions)
	prefix := historyPrefix(rec.Key.Namespace, rec.Key.Path)

	rec.PrevRev = domain.Revision{}

	latest := domain.Revision{Main: math.MaxInt64, Sub: math.MaxInt64}

	err := walkRecordsBackward(bkt.Cursor(), prefix, latest, func(k, _ []byte) (bool, error) {
		rec.PrevRev = parseChangelogKey(k[len(prefix):])

		return true, nil
	})
	if err != nil {
		return err
	}

	key := revisionRecordKey(rec.Key.Namespace, rec.Key.Path, rec.Rev)
	if err := bkt.Put(key, internal.MarshalRevisionRecord(rec)); err != nil {
		return fmt.Errorf("put revision record: %w", err)
	}

	return nil
}

// writeTombstone records the deletion of ref at rev.
func writeTombstone(q bbolt.Querier, ref domain.KeyRef, rev domain.Revision) error {
	return appendRevisionRecord(q, domain.RevisionRecord{Key: ref, Rev: rev, Deleted: true})
}

// liveValueAtRevision returns the value (namespace, path) held at main revision
// rev and the main revision that wrote it, reading revision records first and
// the value-only `history` rows written before records existed after them.
//
// Tombstones are skipped: the value-only history never recorded deletes, and
// its readers expect the last value written at or before rev.
func liveValueAtRevision(q bbolt.Querier, namespace, path string, rev int64) ([]byte, int64, bool, error) {
	prefix := historyPrefix(namespace, path)
	c := q.Bucket(bucketKVRevisions).Cursor()

	var live *domain.RevisionRecord

	upper := domain.Revision{Main: rev, Sub: math.MaxInt64}

	err := walkRecordsBackward(c, prefix, upper, func(k, v []byte) (bool, error) {
		rec, err := decodeRevisionRecord(k, v, prefix, namespace, path)
		if err != nil {
			return true, err
		}

		if rec.Deleted {
			return false, nil
		}

		live = rec

		return true, nil
	})
	if err != nil {
		return nil, 0, false, err
	}

	if live != nil {
		return live.Value, live.Rev.Main, true, nil
	}

	legacyUpper := rev
	if first, ok := firstRecordMain(c, prefix); ok {
		legacyUpper = min(legacyUpper, first-1)
	}

	if legacyUpper < 1 {
		return nil, 0, false, nil
	}

	val, legacyRev, ok := lookupHistoryAtRevision(q.Bucket(bucketHistory), namespace, path, legacyUpper)

	return val, legacyRev, ok, nil
}

// walkRecordsBackward calls visit with the records of the key whose history
// prefix is prefix, newest first, starting at the last one at or before upper.
// It stops when visit returns true or the key's records run out.
func walkRecordsBackward(
	c bbolt.Cursor,
	prefix []byte,
	upper domain.Revision,
	visit func(k, v []byte) (bool, error),
) error {
	seek := append(bytes.Clone(prefix), changelogKey(upper)...)

	k, v := c.Seek(seek)
	if k == nil {
		k, v = c.Last()
	} else if !bytes.Equal(k, seek) {
		k, v = c.Prev()
	}

	for ; k != nil && bytes.HasPrefix(k, prefix); k, v = c.Prev() {
		if !isRevisionRecordOf(k, prefix) {
			continue
		}

		stop, err := visit(k, v)
		if err != nil {
			return err
		}

		if stop {
			return nil
		}
	}

	return nil
}

// firstRecordMain returns the main revision of the key's oldest record. Value-
// only `history` rows below it predate revision records; rows at or above it
// are superseded by them.
func firstRecordMain(c bbolt.Cursor, prefix []byte) (int64, bool) {
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		if isRevisionRecordOf(k, prefix) {
			return parseChangelogKey(k[len(prefix):]).Main, true
		}
	}

	return 0, false
}

func decodeRevisionRecord(k, v, prefix []byte, namespace, path string) (*domain.RevisionRecord, error) {
	rec := &domain.RevisionRecord{
		Key: domain.KeyRef{Namespace: namespace, Path: path},
		Rev: parseChangelogKey(k[len(prefix):]),
	}

	if err := internal.UnmarshalRevisionRecord(v, rec); err != nil {
		return nil, fmt.Errorf("record %x: %w", k, err)
	}

	return rec, nil
}
