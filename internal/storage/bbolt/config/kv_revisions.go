package config

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// ListKeyRevisions returns every revision record of (namespace, path), oldest
// first: one per change since the key's records began, tombstones included.
func (r *Repository) ListKeyRevisions(
	ctx context.Context,
	namespace, path string,
) ([]*domain.RevisionRecord, error) {
	records, err := storage.InReadTx(ctx, r.dbm, func(ctx context.Context) ([]*domain.RevisionRecord, error) {
		c := r.dbm.GetQuerier(ctx).Bucket(bucketKVRevisions).Cursor()
		prefix := keyenc.HistoryPrefix(namespace, path)

		var records []*domain.RevisionRecord

		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			if !isRevisionRecordOf(k, prefix) {
				continue
			}

			rec, err := decodeRevisionRecord(k, v, prefix, namespace, path)
			if err != nil {
				return nil, err
			}

			records = append(records, rec)
		}

		return records, nil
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
	bounds, err := storage.InReadTx(ctx, r.dbm, func(ctx context.Context) (domain.RevisionBounds, error) {
		return readRevisionBounds(r.dbm.GetQuerier(ctx)), nil
	})
	if err != nil {
		return domain.RevisionBounds{}, fmt.Errorf("get revision bounds: %w", err)
	}

	return bounds, nil
}

// ListRevisionRecords returns the revision records of the changes committed
// after main revision sinceRevision, in commit order, up to limit records, and
// the store's bounds, read in the same transaction so the two agree.
//
// A revision is never split: once limit is reached, the remaining records of
// the last revision are still returned, so a caller paging by the last
// record's main revision neither skips nor repeats a change.
//
// The changelog is the revision-ordered index: its key is the change's
// (main, sub) and its entry names the key changed, so each change costs one
// point lookup of that key's record. A change older than revision records —
// only possible at the compacted revision, where the migration left the store
// — is rebuilt from its changelog entry and the value-only history.
//
// withPrev also fills page.Prev (see domain.RevisionPage), following each
// record's PrevRev link: one point lookup per change, more only when its key
// changed earlier in the same revision.
func (r *Repository) ListRevisionRecords(
	ctx context.Context,
	sinceRevision int64,
	limit int,
	withPrev bool,
) (domain.RevisionPage, error) {
	page, err := storage.InReadTx(ctx, r.dbm, func(ctx context.Context) (domain.RevisionPage, error) {
		var page domain.RevisionPage

		q := r.dbm.GetQuerier(ctx)
		page.Bounds = readRevisionBounds(q)

		records, err := listRevisionRecords(q, sinceRevision, limit)
		if err != nil {
			return domain.RevisionPage{}, err
		}

		page.Records = records

		if withPrev {
			page.Prev, err = prevRecords(q.Bucket(bucketKVRevisions), records, page.Bounds.Compacted)
		}

		return page, err
	})
	if err != nil {
		return domain.RevisionPage{}, fmt.Errorf("list revision records: %w", err)
	}

	return page, nil
}

// appendRevisionRecord writes rec as its key's newest record, linking it to the
// record before it. q must be a write transaction's Querier: the link is found
// with a cursor, which sees the records this transaction already wrote, so a
// key changed twice in one transaction links its second record to its first.
//
// A live record is refused for a key a value may no longer be stored under
// (see checkRecordableKey), which makes this the one write boundary every path
// that stores a value — etcd Put, the UI, import — passes. Such a key can only
// exist from before the check, and deleting it must keep working: a path with
// NUL got records from the migration and gets its tombstone, while a key too
// long for a record key has no records for a tombstone to end, so its delete
// is stamped on its kv_unrecorded entry instead.
func appendRevisionRecord(q bbolt.Querier, rec domain.RevisionRecord) error {
	if rec.Deleted && !fitsRecordKey(rec.Key) {
		return markUnrecordedDeleted(q, rec.Key, rec.Rev.Main)
	}

	if !rec.Deleted {
		if err := checkRecordableKey(rec.Key); err != nil {
			return err
		}
	}

	bkt := q.Bucket(bucketKVRevisions)
	prefix := keyenc.HistoryPrefix(rec.Key.Namespace, rec.Key.Path)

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

	return putRecord(bkt, key, rec)
}

// writeTombstone records the deletion of ref at rev.
func writeTombstone(q bbolt.Querier, ref domain.KeyRef, rev domain.Revision) error {
	return appendRevisionRecord(q, domain.RevisionRecord{Key: ref, Rev: rev, Deleted: true})
}

// checkRecordableKey reports a key whose records cannot be stored: one whose
// path holds a NUL byte, whose records would sort among those of the path
// before the NUL (see domain.DecodeStorableKey), or one too long for a record
// key to fit bbolt's key size limit.
func checkRecordableKey(ref domain.KeyRef) error {
	if strings.IndexByte(ref.Path, keyenc.Sep) >= 0 {
		return fmt.Errorf("store key: %w", domain.NewValidationError("path", "path must not contain NUL bytes"))
	}

	if !fitsRecordKey(ref) {
		return fmt.Errorf("store key: %w", domain.NewValidationError("path", fmt.Sprintf(
			"namespace and path are %d bytes too long", recordKeySize(ref)-maxBoltKeySize)))
	}

	return nil
}

func putRecord(bkt bbolt.Bucket, key []byte, rec domain.RevisionRecord) error {
	data, err := internal.MarshalRevisionRecord(rec)
	if err != nil {
		return fmt.Errorf("put revision record: %w", err)
	}

	if err := bkt.Put(key, data); err != nil {
		return fmt.Errorf("put revision record: %w", err)
	}

	return nil
}

// liveValueAtRevision returns the value (namespace, path) held at main revision
// rev and the revision that wrote it: the later of the last live revision
// record and the last value-only `history` row at or before rev, the record
// on a tie. The rows predate records, except those a rolled-back release wrote
// between records; either way the later write is the value the key held.
// A row's revision has sub 0: each revision held a single change then.
//
// Tombstones are skipped: the value-only history never recorded deletes, and
// its readers expect the last value written at or before rev.
func liveValueAtRevision(
	q bbolt.Querier,
	namespace, path string,
	rev int64,
) ([]byte, domain.Revision, bool, error) {
	prefix := keyenc.HistoryPrefix(namespace, path)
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
		return nil, domain.Revision{}, false, err
	}

	val, legacyRev, ok := lookupHistoryAtRevision(q.Bucket(bucketHistory), namespace, path, rev)
	if ok && (live == nil || legacyRev > live.Rev.Main) {
		return val, domain.Revision{Main: legacyRev}, true, nil
	}

	if live != nil {
		return live.Value, live.Rev, true, nil
	}

	return nil, domain.Revision{}, false, nil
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
	return decodeRecord(k, v, prefix, domain.KeyRef{Namespace: namespace, Path: path}, true)
}

// decodeRecord decodes the record stored under k; withValue false leaves its
// Value nil without copying it.
func decodeRecord(k, v, prefix []byte, ref domain.KeyRef, withValue bool) (*domain.RevisionRecord, error) {
	rec := &domain.RevisionRecord{
		Key: ref,
		Rev: parseChangelogKey(k[len(prefix):]),
	}

	unmarshal := internal.UnmarshalRevisionRecordMeta
	if withValue {
		unmarshal = internal.UnmarshalRevisionRecord
	}

	if err := unmarshal(v, rec); err != nil {
		return nil, fmt.Errorf("record %x: %w", k, err)
	}

	return rec, nil
}

func readRevisionBounds(q bbolt.Querier) domain.RevisionBounds {
	sys := q.Bucket(bucketSys)

	return domain.RevisionBounds{
		Current:   keyenc.ParseRevision(sys.Get([]byte(sysRevisionKeyName))),
		Compacted: keyenc.ParseRevision(sys.Get([]byte(sysCompactRevisionKeyName))),
	}
}

// listRevisionRecords walks the changelog after sinceRevision and resolves
// each change to its revision record; see ListRevisionRecords.
func listRevisionRecords(q bbolt.Querier, sinceRevision int64, limit int) ([]*domain.RevisionRecord, error) {
	codec := bbolt.JSONCodec[internal.ChangelogEntry]{}
	records := q.Bucket(bucketKVRevisions)

	var out []*domain.RevisionRecord

	c := q.Bucket(bucketChangelog).Cursor()
	for k, v := c.Seek(keyenc.RevisionBytes(sinceRevision + 1)); k != nil; k, v = c.Next() {
		rev := parseChangelogKey(k)
		// A page never splits a revision, so limit bounds the page only up
		// to the last revision it reaches: a Txn or DeleteRange that changed
		// a million keys at one revision comes back whole, held in memory at
		// once. Splitting it would make a caller paging by main revision skip
		// or repeat changes.
		if len(out) >= limit && (len(out) == 0 || rev.Main != out[len(out)-1].Rev.Main) {
			break
		}

		var e internal.ChangelogEntry
		if err := codec.Unmarshal(v, &e); err != nil {
			return nil, fmt.Errorf("unmarshal changelog entry %x: %w", k, err)
		}

		rec, err := recordOfChange(q, records, e.Key(), e, rev)
		if err != nil {
			return nil, err
		}

		out = append(out, rec)
	}

	return out, nil
}

// recordOfChange returns the revision record the change e made at rev.
func recordOfChange(
	q bbolt.Querier,
	records bbolt.Bucket,
	ref domain.KeyRef,
	e internal.ChangelogEntry,
	rev domain.Revision,
) (*domain.RevisionRecord, error) {
	key := revisionRecordKey(ref.Namespace, ref.Path, rev)
	if v := records.Get(key); v != nil {
		return decodeRevisionRecord(key, v, keyenc.HistoryPrefix(ref.Namespace, ref.Path), ref.Namespace, ref.Path)
	}

	rec := &domain.RevisionRecord{
		Key:     ref,
		Rev:     rev,
		Deleted: domain.EventType(e.Type) == domain.EventTypeDeleted,
	}

	if rec.Deleted {
		return rec, nil
	}

	val, _, _, err := liveValueAtRevision(q, ref.Namespace, ref.Path, rev.Main)
	if err != nil {
		return nil, err
	}

	rec.Value = val
	rec.Version = e.Version

	return rec, nil
}

// prevRecords resolves the previous state of every change in records; see
// domain.RevisionPage.Prev.
//
// The previous state depends only on the key and the main revision, so it is
// resolved once per key and revision: a transaction that changed one key many
// times would otherwise walk the same lengthening chain for every change.
func prevRecords(
	bkt bbolt.Bucket,
	records []*domain.RevisionRecord,
	compacted int64,
) (map[domain.Revision]*domain.RevisionRecord, error) {
	type keyAtRevision struct {
		ref  domain.KeyRef
		main int64
	}

	prev := make(map[domain.Revision]*domain.RevisionRecord)
	resolved := make(map[keyAtRevision]*domain.RevisionRecord)

	for _, rec := range records {
		// etcd reads PrevKv with a range at the event's revision minus one,
		// so it omits it for a create (a PUT at version 1) and when that
		// revision lies below the compacted one.
		if rec.Rev.Main <= compacted || (!rec.Deleted && rec.Version == 1) {
			continue
		}

		at := keyAtRevision{ref: rec.Key, main: rec.Rev.Main}

		p, seen := resolved[at]
		if !seen {
			before, found, err := prevRecordOf(bkt, rec)
			if err != nil {
				return nil, err
			}

			if found {
				p = before
			}

			resolved[at] = p
		}

		if p != nil {
			prev[rec.Rev] = p
		}
	}

	return prev, nil
}

// prevRecordOf returns the live record rec's key held at main revision
// rec.Rev.Main-1, the state etcd reads for an event's PrevKv; found is false
// when the key did not exist then.
//
// The PrevRev chain is followed past records of the same main revision: a key
// changed twice in one transaction reports the state before the transaction,
// as etcd does. A missing link means history the store no longer holds, which
// is reported as not found.
func prevRecordOf(bkt bbolt.Bucket, rec *domain.RevisionRecord) (*domain.RevisionRecord, bool, error) {
	prefix := keyenc.HistoryPrefix(rec.Key.Namespace, rec.Key.Path)

	for link := rec.PrevRev; link != (domain.Revision{}); {
		key := revisionRecordKey(rec.Key.Namespace, rec.Key.Path, link)

		v := bkt.Get(key)
		if v == nil {
			return nil, false, nil
		}

		p, err := decodeRevisionRecord(key, v, prefix, rec.Key.Namespace, rec.Key.Path)
		if err != nil {
			return nil, false, err
		}

		if p.Rev.Main < rec.Rev.Main {
			return p, !p.Deleted, nil
		}

		link = p.PrevRev
	}

	return nil, false, nil
}
