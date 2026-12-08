package config

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	storagebbolt "github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// This file uses only what predates the kv_unrecorded index, so its
// regression test also builds against the code before the fix.

// longKeyPath is the longest key the writer before revision records accepted:
// its meta key ("ns" NUL path, +1 byte) and its legacy history key ("ns" NUL
// path NUL + 8 bytes, +10 bytes) both fit bbolt's 32768-byte key size limit,
// while its revision-record keys ("ns" NUL path NUL + 16 bytes, +18 bytes) do
// not: len("ns")+len(path) is 32758.
var longKeyPath = "/m" + strings.Repeat("x", 32758-len("ns")-len("/m"))

// legacyKey is one key of a store written by a binary that wrote no revision
// records and accepted keys too long for a record key.
type legacyKey struct {
	path  string
	value string
	rev   int64
}

// writeLegacyKeys creates keys with raw bucket writes, the way a binary that
// predates revision records did: meta, content, the value-only history (when
// its key fits) and an 8-byte changelog entry, each key at its own revision.
// sys/revision ends at the highest one.
func writeLegacyKeys(t *testing.T, mgr *bbolt.DBManager, keys []legacyKey) {
	t.Helper()

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
		q := mgr.GetQuerier(ctx)

		var last int64

		for _, k := range keys {
			at := base.Add(time.Duration(k.rev) * time.Minute)
			key := configKey("ns", k.path)

			meta := internal.ConfigMeta{
				ContentHash:    computeHash([]byte(k.value)),
				Format:         string(domain.FormatJSON),
				Version:        1,
				Revision:       k.rev,
				CreateRevision: k.rev,
				CreatedAt:      at,
				UpdatedAt:      at,
			}
			if err := bbolt.Put(q, bucketMeta, key, meta); err != nil {
				return err
			}

			if err := q.Bucket(bucketContent).Put(key, []byte(k.value)); err != nil {
				return err
			}

			// The old writer wrote a history row for every put, so a key it
			// accepted always has one: fail loudly rather than build a
			// fixture the old writer could not have produced.
			if err := q.Bucket(bucketHistory).Put(historyKey("ns", k.path, k.rev), []byte(k.value)); err != nil {
				return err
			}

			entry := internal.ChangelogEntry{
				Type:      int(domain.EventTypeCreated),
				Path:      k.path,
				Namespace: "ns",
				Version:   k.rev,
				Timestamp: at,
			}
			if err := bbolt.Put(q, bucketChangelog, keyenc.RevisionBytes(k.rev), entry); err != nil {
				return err
			}

			last = max(last, k.rev)
		}

		return q.Bucket(bucketSys).Put([]byte(sysRevisionKeyName), keyenc.RevisionBytes(last))
	})
	require.NoError(t, err)
}

// newLongKeyPreRecordRepo opens a store written before revision records
// existed, holding a key too long for a record key between two normal ones:
//
//	rev 1  /a           created  "a1"
//	rev 2  longKeyPath  created  "long2"
//	rev 3  /z           created  "z3"
func newLongKeyPreRecordRepo(t *testing.T) *Repository {
	t.Helper()

	store, err := storagebbolt.Open(filepath.Join(t.TempDir(), "long-key.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	mgr := bbolt.NewManager(store.DB())

	writeLegacyKeys(t, mgr, []legacyKey{
		{path: "/a", value: "a1", rev: 1},
		{path: longKeyPath, value: "long2", rev: 2},
		{path: "/z", value: "z3", rev: 3},
	})

	return NewRepository(mgr)
}

// assertRangeAt checks a range at rev, both with values and keys-only. A nil
// want expects no key.
func assertRangeAt(t *testing.T, repo *Repository, kr domain.KeyRange, rev int64, want []*domain.KVPair) {
	t.Helper()

	for _, keysOnly := range []bool{false, true} {
		kvs, more, err := repo.RangeQuery(t.Context(), kr, 0, rev, keysOnly)
		require.NoError(t, err, "rev=%d keysOnly=%v", rev, keysOnly)
		assert.False(t, more, "rev=%d keysOnly=%v", rev, keysOnly)

		wantKVs := want
		if keysOnly && want != nil {
			wantKVs = make([]*domain.KVPair, 0, len(want))

			for _, kv := range want {
				stripped := *kv
				stripped.Value = nil
				wantKVs = append(wantKVs, &stripped)
			}
		}

		require.Len(t, kvs, len(wantKVs), "rev=%d keysOnly=%v", rev, keysOnly)
		assert.Equal(t, wantKVs, kvs, "rev=%d keysOnly=%v", rev, keysOnly)
	}
}

// TestRepository_RangeQuery_AtRevisionLongLegacyKey is the regression for a key
// written by an older binary that is too long for a revision-record key but
// whose meta key fits: the migration used to skip it, so a range at a past
// revision, which reads records, silently left it out.
func TestRepository_RangeQuery_AtRevisionLongLegacyKey(t *testing.T) {
	t.Parallel()

	repo := newLongKeyPreRecordRepo(t)
	ctx := t.Context()

	_, err := repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)

	longRef := domain.KeyRef{Namespace: "ns", Path: longKeyPath}
	nsRange := domaintest.NamespaceKeyRange("ns")
	longRange := domaintest.SingleKeyRange(longRef)

	a1 := &domain.KVPair{
		Namespace: "ns", Path: "/a", Value: []byte("a1"),
		CreateRevision: 1, ModRevision: 1, Version: 1,
	}
	a4 := &domain.KVPair{
		Namespace: "ns", Path: "/a", Value: []byte("a4"),
		CreateRevision: 1, ModRevision: 4, Version: 2,
	}
	long := &domain.KVPair{
		Namespace: "ns", Path: longKeyPath, Value: []byte("long2"),
		CreateRevision: 2, ModRevision: 2, Version: 1,
	}
	z3 := &domain.KVPair{
		Namespace: "ns", Path: "/z", Value: []byte("z3"),
		CreateRevision: 3, ModRevision: 3, Version: 1,
	}

	// At the migration boundary (current revision 3).
	assertRangeAt(t, repo, nsRange, 3, []*domain.KVPair{a1, long, z3})
	assertRangeAt(t, repo, longRange, 3, []*domain.KVPair{long})

	// A write to another key keeps the long key visible at both revisions.
	_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a4"), domain.LeaseAssignment{})
	require.NoError(t, err)
	require.Equal(t, int64(4), rev)

	assertRangeAt(t, repo, nsRange, 3, []*domain.KVPair{a1, long, z3})
	assertRangeAt(t, repo, nsRange, 4, []*domain.KVPair{a4, long, z3})
	assertRangeAt(t, repo, longRange, 4, []*domain.KVPair{long})

	// Deleting the long key hides it from revision 5 on, but not before.
	_, rev, err = repo.DeleteKeys(ctx, []domain.KeyRef{longRef}, false)
	require.NoError(t, err)
	require.Equal(t, int64(5), rev)

	assertRangeAt(t, repo, nsRange, 4, []*domain.KVPair{a4, long, z3})
	assertRangeAt(t, repo, longRange, 4, []*domain.KVPair{long})
	assertRangeAt(t, repo, nsRange, 5, []*domain.KVPair{a4, z3})
	assertRangeAt(t, repo, longRange, 5, nil)
	assertRangeAt(t, repo, nsRange, 0, []*domain.KVPair{a4, z3})
	assertRangeAt(t, repo, longRange, 0, nil)
}
