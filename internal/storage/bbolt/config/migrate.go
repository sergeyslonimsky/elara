package config

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// RevisionRepair reports what ReconcileRevisionRecords repaired. It is the
// zero value when the store needed no repair.
type RevisionRepair struct {
	// LegacyChanges counts the changes written without revision records.
	LegacyChanges int
	// Reseeded counts the keys whose newest record disagreed with their
	// current state and got a fresh one.
	Reseeded int
	// Tombstoned counts the keys deleted without a tombstone that got one.
	Tombstoned int
	// Compacted is the compacted revision the repair raised the store to.
	Compacted int64
	// Unrecorded counts the live keys too long for a record key after the
	// repair (see RevisionMigration.Unrecorded).
	Unrecorded int
}

// RevisionMigration reports the state MigrateRevisionRecords left the store
// in.
type RevisionMigration struct {
	// Seeded counts the keys this run gave their first record.
	Seeded int
	// Unrecorded counts the live keys too long for a record key, on every
	// run: they are answered from kv_unrecorded (see putUnrecorded) and a
	// put to any of them is refused until it is deleted.
	Unrecorded int
}

// MigrateRevisionRecords brings a database written before revision records
// existed to the record format, and reports how many keys it seeded. It is
// meant to run at every startup, before the store serves requests; only the
// first run changes anything.
//
// Every live key gets one record at its current revision, carrying its current
// value, version, create revision and lease, so reads at the current revision
// can be answered from records alone. Nothing older can be — the value-only
// `history` rows lack the version, create revision and lease, and deletes left
// no trace — so the compacted revision is set to the current one: the store
// starts out answering only from here on, as an etcd compacted at that
// revision would. The `history` rows are left as they are; the Web UI history
// still reads them for revisions older than a key's first record.
//
// Idempotent: a marker in `sys` makes every later run a no-op, and a key that
// already has records is skipped.
//
// A key too long for a record key (see checkRecordableKey) gets an entry in
// kv_unrecorded instead, so a store holding one still upgrades: reads at past
// revisions find it through that entry, and a put to it is refused until it
// is deleted.
func (r *Repository) MigrateRevisionRecords(ctx context.Context) (RevisionMigration, error) {
	out, err := storage.InTx(ctx, r.dbm, func(ctx context.Context) (RevisionMigration, error) {
		q := r.dbm.GetQuerier(ctx)
		sys := q.Bucket(bucketSys)

		if sys.Get([]byte(sysKVRevisionsMigratedName)) != nil {
			return RevisionMigration{Unrecorded: countUnrecorded(q)}, nil
		}

		n, err := seedRevisionRecords(q)
		if err != nil {
			return RevisionMigration{}, err
		}

		out := RevisionMigration{Seeded: n, Unrecorded: countUnrecorded(q)}

		return out, markRecordsBegin(q, readRevisionBounds(q).Current)
	})
	if err != nil {
		return RevisionMigration{}, fmt.Errorf("migrate revision records: %w", err)
	}

	return out, nil
}

// ReconcileRevisionRecords repairs the revision records after a binary that
// predates them wrote to the store, and reports what it repaired. It is meant
// to run at every startup, after MigrateRevisionRecords and before the store
// serves requests.
//
// Such a binary — an older release the server was rolled back to — keeps
// meta, content, the value-only history and the changelog up to date, but
// writes no records and no tombstones, and logs each change under the 8-byte
// changelog key this binary never writes. Left alone, a range at the current
// revision would return keys it deleted and the values they had before it ran.
// Its 8-byte keys above the revision the records were last brought up to date
// at (the migration marker) are what detects it; finding none is the cheap,
// common case, bounded by the changelog the retention window keeps.
//
// The repair is the migration again, restricted to what drifted: every key
// whose newest record disagrees with its meta gets a record at the meta's
// revision, and every key whose newest record is live but which no longer
// exists gets a tombstone, at the revision that deleted it when the changelog
// names one. kv_unrecorded is rebuilt from the current state, since that
// binary may have created, changed or deleted keys too long for a record
// key. What happened in between is not recoverable, so the compacted
// revision and the marker move up to the current revision, as the migration
// left them. One write transaction holds it all, so a crash repeats the whole
// repair on the next start; a second run finds nothing to repair.
func (r *Repository) ReconcileRevisionRecords(ctx context.Context) (RevisionRepair, error) {
	repair, err := storage.InTx(ctx, r.dbm, func(ctx context.Context) (RevisionRepair, error) {
		q := r.dbm.GetQuerier(ctx)

		marker := q.Bucket(bucketSys).Get([]byte(sysKVRevisionsMigratedName))
		if marker == nil {
			return RevisionRepair{}, nil
		}

		legacy, err := scanLegacyChanges(q, parseRevision(marker))
		if err != nil || legacy.count == 0 {
			return RevisionRepair{}, err
		}

		if err := clearUnrecorded(q); err != nil {
			return RevisionRepair{}, err
		}

		reseeded, err := reseedStaleRecords(q)
		if err != nil {
			return RevisionRepair{}, err
		}

		tombstoned, err := tombstoneDeletedKeys(ctx, q, legacy.deletes)
		if err != nil {
			return RevisionRepair{}, err
		}

		current := readRevisionBounds(q).Current
		repair := RevisionRepair{
			LegacyChanges: legacy.count,
			Reseeded:      reseeded,
			Tombstoned:    tombstoned,
			Compacted:     current,
			Unrecorded:    countUnrecorded(q),
		}

		return repair, markRecordsBegin(q, current)
	})
	if err != nil {
		return RevisionRepair{}, fmt.Errorf("reconcile revision records: %w", err)
	}

	return repair, nil
}

// markRecordsBegin compacts the store at rev and stores rev as the migration
// marker: the revision from which revision records hold every change.
func markRecordsBegin(q bbolt.Querier, rev int64) error {
	sys := q.Bucket(bucketSys)
	boundary := revisionBytes(rev)

	if err := sys.Put([]byte(sysCompactRevisionKeyName), boundary); err != nil {
		return fmt.Errorf("put compact revision: %w", err)
	}

	if err := sys.Put([]byte(sysKVRevisionsMigratedName), boundary); err != nil {
		return fmt.Errorf("put migration marker: %w", err)
	}

	return nil
}

// seedRevisionRecords writes one record per live key at its current revision,
// or indexes it in kv_unrecorded when it is too long for a record key. q must
// be a write transaction's Querier.
func seedRevisionRecords(q bbolt.Querier) (int, error) {
	records := q.Bucket(bucketKVRevisions)
	unrecorded := q.Bucket(bucketKVUnrecorded)

	var seeded int

	err := walkMeta(q, func(rec domain.RevisionRecord) error {
		if !fitsRecordKey(rec.Key) {
			return putUnrecorded(unrecorded, rec)
		}

		if err := markNULPath(q, rec.Key); err != nil {
			return err
		}

		if _, ok := firstRecordMain(records.Cursor(), historyPrefix(rec.Key.Namespace, rec.Key.Path)); ok {
			return nil
		}

		seeded++

		return putSeededRecord(records, rec)
	})

	return seeded, err
}

// legacyChanges summarises the changes logged under 8-byte changelog keys
// after the migration marker.
type legacyChanges struct {
	count int
	// deletes maps a config key to the main revision of its last delete.
	deletes map[string]int64
}

// scanLegacyChanges collects the changes logged under 8-byte changelog keys
// after main revision marker.
func scanLegacyChanges(q bbolt.Querier, marker int64) (legacyChanges, error) {
	codec := bbolt.JSONCodec[internal.ChangelogEntry]{}
	out := legacyChanges{deletes: make(map[string]int64)}

	c := q.Bucket(bucketChangelog).Cursor()
	for k, v := c.Seek(revisionBytes(marker + 1)); k != nil; k, v = c.Next() {
		if len(k) != revisionSize {
			continue
		}

		var e internal.ChangelogEntry
		if err := codec.Unmarshal(v, &e); err != nil {
			return legacyChanges{}, fmt.Errorf("unmarshal changelog entry %x: %w", k, err)
		}

		out.count++

		if domain.EventType(e.Type) == domain.EventTypeDeleted {
			ref := e.Key()
			out.deletes[string(configKey(ref.Namespace, ref.Path))] = parseRevision(k)
		}
	}

	return out, nil
}

// reseedStaleRecords writes a record at the meta's revision for every live key
// whose newest record does not hold its current state, and indexes every key
// too long for a record key in kv_unrecorded.
func reseedStaleRecords(q bbolt.Querier) (int, error) {
	records := q.Bucket(bucketKVRevisions)
	unrecorded := q.Bucket(bucketKVUnrecorded)

	var reseeded int

	err := walkMeta(q, func(want domain.RevisionRecord) error {
		if !fitsRecordKey(want.Key) {
			return putUnrecorded(unrecorded, want)
		}

		if err := markNULPath(q, want.Key); err != nil {
			return err
		}

		newest, err := newestRecord(records.Cursor(), want.Key)
		if err != nil {
			return err
		}

		if newest != nil && recordHoldsState(newest, want) {
			return nil
		}

		reseeded++

		return putSeededRecord(records, want)
	})

	return reseeded, err
}

// tombstoneDeletedKeys writes a tombstone for every key whose newest record is
// live but which no longer exists. The tombstone goes at the revision deletes
// names for the key, so its changelog entry resolves to it; without one, it
// gets a revision of its own, logged like any delete.
func tombstoneDeletedKeys(ctx context.Context, q bbolt.Querier, deletes map[string]int64) (int, error) {
	meta := q.Bucket(bucketMeta)
	records := q.Bucket(bucketKVRevisions)

	var tombstoned int

	for _, ref := range recordedKeys(records.Cursor()) {
		key := configKey(ref.Namespace, ref.Path)
		if meta.Get(key) != nil {
			continue
		}

		newest, err := newestRecord(records.Cursor(), ref)
		if err != nil {
			return 0, err
		}

		if newest == nil || newest.Deleted {
			continue
		}

		if err := writeLostTombstone(ctx, q, ref, newest.Rev.Main, deletes[string(key)]); err != nil {
			return 0, err
		}

		tombstoned++
	}

	return tombstoned, nil
}

// writeLostTombstone records the deletion of ref, whose newest record is at
// main revision newest, at deletedAt when that lies after it.
func writeLostTombstone(ctx context.Context, q bbolt.Querier, ref domain.KeyRef, newest, deletedAt int64) error {
	if deletedAt > newest {
		return writeTombstone(q, ref, domain.Revision{Main: deletedAt})
	}

	rev, err := allocateRevision(ctx, q)
	if err != nil {
		return err
	}

	if err := writeTombstone(q, ref, rev); err != nil {
		return err
	}

	return writeChangelog(q, rev, domain.EventTypeDeleted, ref.Path, ref.Namespace, 0)
}

// walkMeta calls visit with the record of every live key's current state.
func walkMeta(q bbolt.Querier, visit func(rec domain.RevisionRecord) error) error {
	content := q.Bucket(bucketContent)
	codec := bbolt.JSONCodec[internal.ConfigMeta]{}

	c := q.Bucket(bucketMeta).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		var m internal.ConfigMeta
		if err := codec.Unmarshal(v, &m); err != nil {
			return fmt.Errorf("unmarshal meta for key %q: %w", k, err)
		}

		namespace, path := parseConfigKey(k)

		err := visit(domain.RevisionRecord{
			Key:       domain.KeyRef{Namespace: namespace, Path: path},
			Rev:       domain.Revision{Main: m.Revision},
			Value:     content.Get(k),
			Version:   m.Version,
			CreateRev: m.CreateRevision,
			Lease:     m.Lease,
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// putSeededRecord writes rec as a record with no link to an earlier one: the
// history before it is compacted.
func putSeededRecord(records bbolt.Bucket, rec domain.RevisionRecord) error {
	return putRecord(records, revisionRecordKey(rec.Key.Namespace, rec.Key.Path, rec.Rev), rec)
}

// fitsRecordKey reports whether ref's record keys fit bbolt's key size limit.
// Unlike checkRecordableKey it allows a NUL byte in the path: the migration
// seeds every key written before NUL was refused.
func fitsRecordKey(ref domain.KeyRef) bool {
	return recordKeySize(ref) <= maxBoltKeySize
}

// markNULPath sets sysKVNULPathsName when ref's path holds NUL, before ref
// gets records. Seeding visits every live key, so a key that already has
// records from an earlier run is flagged too.
func markNULPath(q bbolt.Querier, ref domain.KeyRef) error {
	if strings.IndexByte(ref.Path, keySep) < 0 {
		return nil
	}

	if err := q.Bucket(bucketSys).Put([]byte(sysKVNULPathsName), []byte{1}); err != nil {
		return fmt.Errorf("put NUL path flag: %w", err)
	}

	return nil
}

// newestRecord returns ref's newest record, nil when it has none.
func newestRecord(c bbolt.Cursor, ref domain.KeyRef) (*domain.RevisionRecord, error) {
	prefix := historyPrefix(ref.Namespace, ref.Path)
	latest := domain.Revision{Main: math.MaxInt64, Sub: math.MaxInt64}

	var newest *domain.RevisionRecord

	err := walkRecordsBackward(c, prefix, latest, func(k, v []byte) (bool, error) {
		rec, err := decodeRevisionRecord(k, v, prefix, ref.Namespace, ref.Path)
		newest = rec

		return true, err
	})

	return newest, err
}

// recordHoldsState reports whether rec is the live record want describes.
func recordHoldsState(rec *domain.RevisionRecord, want domain.RevisionRecord) bool {
	return !rec.Deleted &&
		rec.Rev.Main == want.Rev.Main &&
		rec.Version == want.Version &&
		rec.CreateRev == want.CreateRev &&
		rec.Lease == want.Lease &&
		bytes.Equal(rec.Value, want.Value)
}

// recordedKeys returns every key that has revision records, in bucket order.
func recordedKeys(c bbolt.Cursor) []domain.KeyRef {
	var (
		refs []domain.KeyRef
		last []byte
	)

	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		if len(k) <= changelogKeySize {
			continue
		}

		// The record key is the history prefix, "<ns>\x00<path>\x00", then
		// the revision.
		prefix := k[:len(k)-changelogKeySize]
		if bytes.Equal(prefix, last) {
			continue
		}

		last = bytes.Clone(prefix)
		namespace, path := parseConfigKey(prefix[:len(prefix)-1])
		refs = append(refs, domain.KeyRef{Namespace: namespace, Path: path})
	}

	return refs
}
