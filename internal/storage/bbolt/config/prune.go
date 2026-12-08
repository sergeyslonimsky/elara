package config

import (
	"bytes"
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const (
	// sysPruneChangelogCursorName holds the changelog key pruning last
	// processed. Everything at or before it has been pruned as far as the
	// boundary of that run allowed; a later run resumes after it.
	sysPruneChangelogCursorName = "prune_changelog_cursor"
	// sysPruneHistoryCursorName holds the `history` key the scan of value-only
	// rows last reached, while a scan is in progress.
	sysPruneHistoryCursorName = "prune_history_cursor"
	// sysPruneHistoryBoundName holds the revision the scan of value-only rows
	// in progress prunes up to, or the last completed one pruned up to.
	sysPruneHistoryBoundName = "prune_history_bound"
)

// AdvanceCompactRevision raises the compacted revision to rev and returns the
// compacted revision now stored. It never lowers it and never raises it past
// the current revision, so a stale or oversized rev is harmless.
func (r *Repository) AdvanceCompactRevision(ctx context.Context, rev int64) (int64, error) {
	compacted, err := storage.InTx(ctx, r.dbm, func(ctx context.Context) (int64, error) {
		q := r.dbm.GetQuerier(ctx)
		bounds := readRevisionBounds(q)

		compacted := max(bounds.Compacted, min(rev, bounds.Current))
		if compacted == bounds.Compacted {
			return compacted, nil
		}

		if err := q.Bucket(bucketSys).
			Put([]byte(sysCompactRevisionKeyName), keyenc.RevisionBytes(compacted)); err != nil {
			return 0, fmt.Errorf("put compact revision: %w", err)
		}

		return compacted, nil
	})
	if err != nil {
		return 0, fmt.Errorf("advance compact revision: %w", err)
	}

	return compacted, nil
}

// PruneHistory discards one batch of the history at or below main revision
// upTo and reports whether nothing is left to discard there. upTo is capped at
// the compacted revision: history a read may still ask for is never touched.
//
// What goes is what etcd's compaction drops, short of the changes made at upTo
// itself: every record superseded by a later change of its key that is below
// upTo, and every tombstone below upTo, together with their changelog entries
// — so a deleted key disappears entirely, while each live key keeps its newest
// record at or below upTo and stays answerable there. The changes at upTo stay
// whole until the boundary moves past it, because a watch may start at the
// compacted revision and must receive each of them, deletes included. The
// value-only `history` rows at or below upTo go too; they are older than every
// record.
//
// limit bounds the entries one call examines, so the caller can give each
// batch its own write transaction and let other writers in between. Progress
// is stored in the same transaction as the deletions, so a crash between
// batches loses nothing and the next call resumes where the last one stopped.
func (r *Repository) PruneHistory(ctx context.Context, upTo int64, limit int) (bool, error) {
	done, err := storage.InTx(ctx, r.dbm, func(ctx context.Context) (bool, error) {
		q := r.dbm.GetQuerier(ctx)

		upTo = min(upTo, readRevisionBounds(q).Compacted)
		if upTo < 1 || limit < 1 {
			return true, nil
		}

		examined, changesDone, err := pruneChangesBelow(q, upTo, limit)
		if err != nil || !changesDone || examined >= limit {
			return false, err
		}

		return pruneLegacyHistory(q, upTo, limit-examined)
	})
	if err != nil {
		return false, fmt.Errorf("prune history: %w", err)
	}

	return done, nil
}

// prunedChange is a changelog entry picked for pruning, copied out of the
// transaction's memory so it survives the deletes made while handling it.
type prunedChange struct {
	key   []byte
	entry internal.ChangelogEntry
}

// pruneChangesBelow prunes the changes below main revision upTo, leaving those
// at upTo whole; see PruneHistory and pruneChanges.
func pruneChangesBelow(q bbolt.Querier, upTo int64, limit int) (int, bool, error) {
	if upTo <= 1 {
		return 0, true, nil
	}

	return pruneChanges(q, upTo-1, limit)
}

// pruneChanges walks the changelog from where the last call stopped, up to
// limit entries at or below upTo, and prunes each; see PruneHistory. It
// returns how many entries it examined and whether it reached past upTo.
//
// Driving the walk by the changelog visits each change once, in commit order:
// at every change, the key's older records are superseded by it and go, so a
// key's newest record at or below upTo is the only one left behind the cursor.
func pruneChanges(q bbolt.Querier, upTo int64, limit int) (int, bool, error) {
	sys := q.Bucket(bucketSys)
	codec := bbolt.JSONCodec[internal.ChangelogEntry]{}

	var batch []prunedChange

	c := q.Bucket(bucketChangelog).Cursor()
	k, v := resumeAfter(c, sys.Get([]byte(sysPruneChangelogCursorName)))

	for ; k != nil && len(batch) < limit; k, v = c.Next() {
		if parseChangelogKey(k).Main > upTo {
			break
		}

		var e internal.ChangelogEntry
		if err := codec.Unmarshal(v, &e); err != nil {
			return 0, false, fmt.Errorf("unmarshal changelog entry %x: %w", k, err)
		}

		batch = append(batch, prunedChange{key: bytes.Clone(k), entry: e})
	}

	done := k == nil || parseChangelogKey(k).Main > upTo

	for i := range batch {
		if err := pruneChange(q, &batch[i]); err != nil {
			return 0, false, err
		}
	}

	if len(batch) == 0 {
		return 0, done, nil
	}

	if err := sys.Put([]byte(sysPruneChangelogCursorName), batch[len(batch)-1].key); err != nil {
		return 0, false, fmt.Errorf("put prune cursor: %w", err)
	}

	return len(batch), done, nil
}

// pruneChange removes the records ch supersedes and, when ch deleted its key
// or has no record, ch itself.
//
// Superseded records go only when ch's own record exists. A change with none
// predates revision records, and the key's state at that point is held by a
// later record (the migration seeded one for every live key), so the entry is
// history like any superseded one. Or the entry has lost the key's identity:
// one written before entries kept a key's exact bytes names a key that is not
// valid UTF-8 by a lossy string, which can be another key's name — whose
// records must stay.
func pruneChange(q bbolt.Querier, ch *prunedChange) error {
	records := q.Bucket(bucketKVRevisions)
	ref := ch.entry.Key()
	rev := parseChangelogKey(ch.key)
	key := revisionRecordKey(ref.Namespace, ref.Path, rev)

	if records.Get(key) != nil {
		if err := pruneRecordsBefore(q, ref, rev); err != nil {
			return err
		}

		var rec domain.RevisionRecord
		if err := internal.UnmarshalRevisionRecordMeta(records.Get(key), &rec); err != nil {
			return fmt.Errorf("record %x: %w", key, err)
		}

		if !rec.Deleted {
			return nil
		}

		if err := records.Delete(key); err != nil {
			return fmt.Errorf("delete tombstone: %w", err)
		}
	}

	if err := q.Bucket(bucketChangelog).Delete(ch.key); err != nil {
		return fmt.Errorf("delete changelog entry: %w", err)
	}

	return nil
}

// pruneRecordsBefore removes every record of ref older than rev, with its
// changelog entry.
func pruneRecordsBefore(q bbolt.Querier, ref domain.KeyRef, rev domain.Revision) error {
	records := q.Bucket(bucketKVRevisions)
	changelog := q.Bucket(bucketChangelog)
	prefix := keyenc.HistoryPrefix(ref.Namespace, ref.Path)

	var older []domain.Revision

	err := walkRecordsBackward(records.Cursor(), prefix, rev, func(k, _ []byte) (bool, error) {
		if r := parseChangelogKey(k[len(prefix):]); r != rev {
			older = append(older, r)
		}

		return false, nil
	})
	if err != nil {
		return err
	}

	for _, r := range older {
		if err := records.Delete(revisionRecordKey(ref.Namespace, ref.Path, r)); err != nil {
			return fmt.Errorf("delete superseded record: %w", err)
		}

		if err := changelog.Delete(changelogKey(r)); err != nil {
			return fmt.Errorf("delete changelog entry: %w", err)
		}

		// A record the migration seeded is logged under the 8-byte key of the
		// revision it was seeded at, which held that single change.
		if r.Sub == 0 {
			if err := changelog.Delete(keyenc.RevisionBytes(r.Main)); err != nil {
				return fmt.Errorf("delete legacy changelog entry: %w", err)
			}
		}
	}

	return nil
}

// pruneLegacyHistory removes the value-only `history` rows at or below upTo,
// examining at most limit rows, and reports whether nothing is left to remove
// there. The bucket is keyed by config rather than by revision, so a scan
// resumes from a stored key and covers the whole bucket.
//
// A whole scan is paid only when it can remove something: nothing writes the
// bucket since the migration, so its rows end at the migration marker, and a
// completed scan up to a bound leaves nothing at or below it. Once the window
// passes the marker, one last scan empties the bucket and later passes skip it.
func pruneLegacyHistory(q bbolt.Querier, upTo int64, limit int) (bool, error) {
	upTo, scan, err := legacyScanBound(q.Bucket(bucketSys), upTo)
	if err != nil || !scan {
		return !scan, err
	}

	return scanLegacyHistory(q, upTo, limit)
}

// scanLegacyHistory continues the scan of value-only rows, removing those at
// or below upTo, and reports whether it reached the end of the bucket.
func scanLegacyHistory(q bbolt.Querier, upTo int64, limit int) (bool, error) {
	sys := q.Bucket(bucketSys)
	history := q.Bucket(bucketHistory)

	var (
		doomed  [][]byte
		last    []byte
		scanned int
	)

	c := history.Cursor()
	k, _ := resumeAfter(c, sys.Get([]byte(sysPruneHistoryCursorName)))

	for ; k != nil && scanned < limit; k, _ = c.Next() {
		scanned++
		last = bytes.Clone(k)

		if len(k) >= keyenc.RevisionSize && keyenc.ParseRevision(k[len(k)-keyenc.RevisionSize:]) <= upTo {
			doomed = append(doomed, last)
		}
	}

	if err := deleteAll(history, doomed); err != nil {
		return false, fmt.Errorf("delete history row: %w", err)
	}

	if k == nil {
		if err := sys.Delete([]byte(sysPruneHistoryCursorName)); err != nil {
			return false, fmt.Errorf("delete history cursor: %w", err)
		}

		return true, nil
	}

	if err := sys.Put([]byte(sysPruneHistoryCursorName), last); err != nil {
		return false, fmt.Errorf("put history cursor: %w", err)
	}

	return false, nil
}

// legacyScanBound returns the revision the scan of value-only rows prunes up
// to on this pass, and false when no scan is needed: the last completed one
// already reached every row at or below upTo. A scan in progress keeps the
// bound it started with, so the bound recorded on completion holds for every
// row it passed — unless upTo is now lower: the rest of that scan would delete
// rows above what this caller allows, so the scan starts over at upTo.
func legacyScanBound(sys bbolt.Bucket, upTo int64) (int64, bool, error) {
	if marker := sys.Get([]byte(sysKVRevisionsMigratedName)); marker != nil {
		upTo = min(upTo, keyenc.ParseRevision(marker))
	}

	bound := keyenc.ParseRevision(sys.Get([]byte(sysPruneHistoryBoundName)))

	if sys.Get([]byte(sysPruneHistoryCursorName)) != nil {
		// A scan from before the bound was recorded finishes at upTo.
		if bound == 0 || bound == upTo {
			return upTo, true, nil
		}

		if bound < upTo {
			return bound, true, nil
		}

		if err := sys.Delete([]byte(sysPruneHistoryCursorName)); err != nil {
			return 0, false, fmt.Errorf("restart history scan: %w", err)
		}
	} else if bound >= upTo {
		return upTo, false, nil
	}

	if err := sys.Put([]byte(sysPruneHistoryBoundName), keyenc.RevisionBytes(upTo)); err != nil {
		return 0, false, fmt.Errorf("put history bound: %w", err)
	}

	return upTo, true, nil
}

// resumeAfter positions c on the first key after last, or on the first key
// when last is nil. last itself may be gone by now.
func resumeAfter(c bbolt.Cursor, last []byte) ([]byte, []byte) {
	if last == nil {
		return c.First()
	}

	k, v := c.Seek(last)
	if k != nil && bytes.Equal(k, last) {
		return c.Next()
	}

	return k, v
}

func deleteAll(bkt bbolt.Bucket, keys [][]byte) error {
	for _, key := range keys {
		if err := bkt.Delete(key); err != nil {
			return fmt.Errorf("delete %x: %w", key, err)
		}
	}

	return nil
}
