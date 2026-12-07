package config

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// MigrateRevisionRecords brings a database written before revision records
// existed to the record format, and reports how many keys it seeded. It is
// meant to run once at startup, before the store serves requests.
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
func (r *Repository) MigrateRevisionRecords(ctx context.Context) (int, error) {
	var seeded int

	err := r.dbm.WithTx(ctx, func(ctx context.Context) error {
		q := r.dbm.GetQuerier(ctx)
		sys := q.Bucket(bucketSys)

		if sys.Get([]byte(sysKVRevisionsMigratedName)) != nil {
			return nil
		}

		n, err := seedRevisionRecords(q)
		if err != nil {
			return err
		}

		seeded = n
		current := sys.Get([]byte(sysRevisionKeyName))
		boundary := revisionBytes(parseRevision(current))

		if err := sys.Put([]byte(sysCompactRevisionKeyName), boundary); err != nil {
			return fmt.Errorf("put compact revision: %w", err)
		}

		// The marker holds the revision the records begin at, for diagnosis.
		if err := sys.Put([]byte(sysKVRevisionsMigratedName), boundary); err != nil {
			return fmt.Errorf("put migration marker: %w", err)
		}

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("migrate revision records: %w", err)
	}

	return seeded, nil
}

// seedRevisionRecords writes one record per live key at its current revision.
// q must be a write transaction's Querier.
func seedRevisionRecords(q bbolt.Querier) (int, error) {
	content := q.Bucket(bucketContent)
	records := q.Bucket(bucketKVRevisions)
	codec := bbolt.JSONCodec[internal.ConfigMeta]{}

	var seeded int

	c := q.Bucket(bucketMeta).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		namespace, path := parseConfigKey(k)
		prefix := historyPrefix(namespace, path)

		if _, ok := firstRecordMain(records.Cursor(), prefix); ok {
			continue
		}

		var m internal.ConfigMeta
		if err := codec.Unmarshal(v, &m); err != nil {
			return 0, fmt.Errorf("unmarshal meta for key %q: %w", k, err)
		}

		rec := domain.RevisionRecord{
			Rev:       domain.Revision{Main: m.Revision},
			Value:     content.Get(k),
			Version:   m.Version,
			CreateRev: m.CreateRevision,
			Lease:     m.Lease,
		}

		key := revisionRecordKey(namespace, path, rec.Rev)
		if err := records.Put(key, internal.MarshalRevisionRecord(rec)); err != nil {
			return 0, fmt.Errorf("put revision record: %w", err)
		}

		seeded++
	}

	return seeded, nil
}
