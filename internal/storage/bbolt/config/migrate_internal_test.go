package config

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/storage"
	storagebbolt "github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// legacyChange is one change of the pre-record fixture: a changelog entry and,
// unless it is a delete, the value-only history row the old write path kept.
type legacyChange struct {
	rev     int64
	path    string
	typ     domain.EventType
	value   string
	wideKey bool // 16-byte main+sub changelog key instead of the 8-byte one
}

// newPreRecordRepo opens a store written in the format before revision records
// existed, using raw bucket writes only:
//
//	rev 1  /gone created  (8-byte changelog key)
//	rev 2  /a    created
//	rev 3  /b    created  (16-byte changelog key)
//	rev 4  /a    updated
//	rev 5  /gone deleted  (no meta left)
//	rev 6  /a    updated  (16-byte changelog key), lease 9
func newPreRecordRepo(t *testing.T) *Repository {
	t.Helper()

	store, err := storagebbolt.Open(filepath.Join(t.TempDir(), "pre-record.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	mgr := bbolt.NewManager(store.DB())
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	changes := []legacyChange{
		{rev: 1, path: "/gone", typ: domain.EventTypeCreated, value: "g1"},
		{rev: 2, path: "/a", typ: domain.EventTypeCreated, value: "a2"},
		{rev: 3, path: "/b", typ: domain.EventTypeCreated, value: "b3", wideKey: true},
		{rev: 4, path: "/a", typ: domain.EventTypeUpdated, value: "a4"},
		{rev: 5, path: "/gone", typ: domain.EventTypeDeleted},
		{rev: 6, path: "/a", typ: domain.EventTypeUpdated, value: "a6", wideKey: true},
	}

	metas := map[string]internal.ConfigMeta{
		"/a": {
			ContentHash:    computeHash([]byte("a6")),
			Format:         string(domain.FormatJSON),
			Version:        3,
			Revision:       6,
			CreateRevision: 2,
			Lease:          9,
			CreatedAt:      base.Add(2 * time.Minute),
			UpdatedAt:      base.Add(6 * time.Minute),
		},
		"/b": {
			ContentHash:    computeHash([]byte("b3")),
			Format:         string(domain.FormatJSON),
			Version:        1,
			Revision:       3,
			CreateRevision: 3,
			CreatedAt:      base.Add(3 * time.Minute),
			UpdatedAt:      base.Add(3 * time.Minute),
		},
	}
	contents := map[string]string{"/a": "a6", "/b": "b3"}

	err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
		q := mgr.GetQuerier(ctx)

		for _, c := range changes {
			if c.typ != domain.EventTypeDeleted {
				if err := q.Bucket(bucketHistory).Put(historyKey("ns", c.path, c.rev), []byte(c.value)); err != nil {
					return err
				}
			}

			key := keyenc.RevisionBytes(c.rev)
			if c.wideKey {
				key = changelogKey(domain.Revision{Main: c.rev})
			}

			entry := internal.ChangelogEntry{
				Type:      int(c.typ),
				Path:      c.path,
				Namespace: "ns",
				Version:   c.rev,
				Timestamp: base.Add(time.Duration(c.rev) * time.Minute),
			}
			if err := bbolt.Put(q, bucketChangelog, key, entry); err != nil {
				return err
			}
		}

		for path := range metas {
			if err := bbolt.Put(q, bucketMeta, configKey("ns", path), metas[path]); err != nil {
				return err
			}

			if err := q.Bucket(bucketContent).Put(configKey("ns", path), []byte(contents[path])); err != nil {
				return err
			}
		}

		return q.Bucket(bucketSys).Put([]byte(sysRevisionKeyName), keyenc.RevisionBytes(6))
	})
	require.NoError(t, err)

	return NewRepository(mgr)
}

// readSnapshot is every read the migration must leave unchanged.
type readSnapshot struct {
	Configs   []*domain.Config
	Range     []*domain.KVPair
	Histories [][]*domain.HistoryEntry
	AtRev     []*domain.HistoryEntry
	// ValueAt is the Web UI's point-in-time value of every key at every
	// revision, "" where there is none.
	ValueAt map[string]string
}

func takeReadSnapshot(t *testing.T, repo *Repository) readSnapshot {
	t.Helper()

	ctx := t.Context()

	var s readSnapshot

	for _, path := range []string{"/a", "/b"} {
		cfg, err := repo.Get(ctx, path, "ns")
		require.NoError(t, err)

		s.Configs = append(s.Configs, cfg)
	}

	kvs, _, err := repo.RangeQuery(ctx, domaintest.NamespaceKeyRange("ns"), 0, 0, false)
	require.NoError(t, err)

	s.Range = kvs

	for _, path := range []string{"/a", "/b", "/gone"} {
		hist, err := repo.GetConfigHistory(ctx, path, "ns", 100)
		require.NoError(t, err)

		s.Histories = append(s.Histories, hist)
	}

	for _, at := range []struct {
		path string
		rev  int64
	}{{"/a", 2}, {"/a", 5}, {"/a", 6}, {"/gone", 1}, {"/gone", 5}} {
		entry, err := repo.GetAtRevision(ctx, at.path, "ns", at.rev)
		require.NoError(t, err)

		s.AtRev = append(s.AtRev, entry)
	}

	s.ValueAt = map[string]string{}

	for _, path := range []string{"/a", "/b", "/gone"} {
		for rev := int64(1); rev <= 6; rev++ {
			var val string

			entry, err := repo.GetAtRevision(ctx, path, "ns", rev)
			switch {
			case errors.Is(err, storage.ErrResourceNotFound):
			case err != nil:
				require.NoError(t, err)
			default:
				val = entry.Content
			}

			s.ValueAt[fmt.Sprintf("%s@%d", path, rev)] = val
		}
	}

	return s
}

func TestRepository_MigrateRevisionRecords(t *testing.T) {
	t.Parallel()

	repo := newPreRecordRepo(t)
	ctx := t.Context()

	before := takeReadSnapshot(t, repo)
	require.Equal(t, "a4", before.ValueAt["/a@5"], "fixture sanity")

	migration, err := repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)
	assert.Equal(t, RevisionMigration{Seeded: 2}, migration)

	bounds, err := repo.RevisionBounds(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.RevisionBounds{Current: 6, Compacted: 6}, bounds)

	wantRecords := map[string][]*domain.RevisionRecord{
		"/a": {{
			Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
			Rev:       domain.Revision{Main: 6},
			Value:     []byte("a6"),
			Version:   3,
			CreateRev: 2,
			Lease:     9,
		}},
		"/b": {{
			Key:       domain.KeyRef{Namespace: "ns", Path: "/b"},
			Rev:       domain.Revision{Main: 3},
			Value:     []byte("b3"),
			Version:   1,
			CreateRev: 3,
		}},
		"/gone": nil,
	}

	for path, want := range wantRecords {
		got, err := repo.ListKeyRevisions(ctx, "ns", path)
		require.NoError(t, err)
		assert.Equal(t, want, got, path)
	}

	assert.Equal(t, before, takeReadSnapshot(t, repo), "the migration changes no read")

	// A second run is a no-op.
	migration, err = repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)
	assert.Zero(t, migration)

	again, err := repo.RevisionBounds(ctx)
	require.NoError(t, err)
	assert.Equal(t, bounds, again)

	for path, want := range wantRecords {
		got, err := repo.ListKeyRevisions(ctx, "ns", path)
		require.NoError(t, err)
		assert.Equal(t, want, got, path)
	}

	// A write after the migration links to the seeded record.
	_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a7"), domain.LeaseAssignment{})
	require.NoError(t, err)
	require.Equal(t, int64(7), rev)

	records, err := repo.ListKeyRevisions(ctx, "ns", "/a")
	require.NoError(t, err)
	require.Len(t, records, 2)
	assert.Equal(t, &domain.RevisionRecord{
		Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
		Rev:       domain.Revision{Main: 7},
		Value:     []byte("a7"),
		Version:   4,
		CreateRev: 2,
		PrevRev:   domain.Revision{Main: 6},
	}, records[1])

	hist, err := repo.GetConfigHistory(ctx, "/a", "ns", 100)
	require.NoError(t, err)
	require.Len(t, hist, len(before.Histories[0])+1)
	assert.Equal(t, int64(7), hist[0].Revision, "the newest entry comes first")
	assert.Equal(t, "a7", hist[0].Content)
	assert.Equal(t, domain.EventTypeUpdated, hist[0].EventType)
	assert.Equal(t, before.Histories[0], hist[1:])
}

func TestRepository_MigrateRevisionRecords_NoKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		sysRev     int64
		wantBounds domain.RevisionBounds
	}{
		{name: "empty store", sysRev: 0, wantBounds: domain.RevisionBounds{}},
		{name: "every key deleted", sysRev: 5, wantBounds: domain.RevisionBounds{Current: 5, Compacted: 5}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store, err := storagebbolt.Open(filepath.Join(t.TempDir(), "empty.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = store.Close() })

			mgr := bbolt.NewManager(store.DB())

			if tt.sysRev > 0 {
				err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
					return mgr.GetQuerier(ctx).
						Bucket(bucketSys).
						Put([]byte(sysRevisionKeyName), keyenc.RevisionBytes(tt.sysRev))
				})
				require.NoError(t, err)
			}

			repo := NewRepository(mgr)

			migration, err := repo.MigrateRevisionRecords(t.Context())
			require.NoError(t, err)
			assert.Zero(t, migration)

			bounds, err := repo.RevisionBounds(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.wantBounds, bounds)
		})
	}
}
