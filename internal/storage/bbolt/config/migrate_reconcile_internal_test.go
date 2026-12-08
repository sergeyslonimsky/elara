package config

import (
	"context"
	"path/filepath"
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

// oldBinaryWrite is one change made by a binary that predates revision
// records: it keeps meta, content, the value-only history and the 8-byte
// changelog, and advances sys/revision, but writes no record and no tombstone.
type oldBinaryWrite struct {
	typ   domain.EventType
	path  string
	value string
	lease int64
	// unlogged leaves the change out of the changelog, as if its entry had
	// been pruned.
	unlogged bool
}

// newReconcileRepo opens a fresh store written by the current binary:
//
//	rev 1  /a created  "a1"
//	rev 2  /b created  "b1"
//	rev 3  /c created  "c1"
//	       MigrateRevisionRecords (marker 3), when migrate is set
//	rev 4  /b updated  "b4"
func newReconcileRepo(t *testing.T, migrate bool) (*Repository, *bbolt.DBManager) {
	t.Helper()

	store, err := storagebbolt.Open(filepath.Join(t.TempDir(), "reconcile.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	mgr := bbolt.NewManager(store.DB())
	repo := NewRepository(mgr)
	ctx := t.Context()

	for _, kv := range []struct{ path, value string }{{"/a", "a1"}, {"/b", "b1"}, {"/c", "c1"}} {
		_, _, err := repo.PutKey(ctx, "ns", kv.path, []byte(kv.value), domain.LeaseAssignment{})
		require.NoError(t, err)
	}

	if migrate {
		_, err := repo.MigrateRevisionRecords(ctx)
		require.NoError(t, err)
	}

	_, rev, err := repo.PutKey(ctx, "ns", "/b", []byte("b4"), domain.LeaseAssignment{})
	require.NoError(t, err)
	require.Equal(t, int64(4), rev, "fixture sanity")

	return repo, mgr
}

// applyOldBinaryWrites replays writes the way a binary predating revision
// records made them, one revision each, with raw bucket writes.
func applyOldBinaryWrites(t *testing.T, mgr *bbolt.DBManager, writes []oldBinaryWrite) {
	t.Helper()

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
		q := mgr.GetQuerier(ctx)
		sys := q.Bucket(bucketSys)

		for _, w := range writes {
			rev := keyenc.ParseRevision(sys.Get([]byte(sysRevisionKeyName))) + 1
			key := configKey("ns", w.path)
			at := base.Add(time.Duration(rev) * time.Minute)

			if err := applyOldBinaryWrite(q, w, key, rev, at); err != nil {
				return err
			}

			if !w.unlogged {
				entry := internal.ChangelogEntry{
					Type:      int(w.typ),
					Path:      w.path,
					Namespace: "ns",
					Version:   rev,
					Timestamp: at,
				}
				if err := bbolt.Put(q, bucketChangelog, keyenc.RevisionBytes(rev), entry); err != nil {
					return err
				}
			}

			if err := sys.Put([]byte(sysRevisionKeyName), keyenc.RevisionBytes(rev)); err != nil {
				return err
			}
		}

		return nil
	})
	require.NoError(t, err)
}

func applyOldBinaryWrite(q bbolt.Querier, w oldBinaryWrite, key []byte, rev int64, at time.Time) error {
	if w.typ == domain.EventTypeDeleted {
		if err := q.Bucket(bucketMeta).Delete(key); err != nil {
			return err
		}

		return q.Bucket(bucketContent).Delete(key)
	}

	meta := internal.ConfigMeta{
		Format:         string(domain.FormatJSON),
		Version:        1,
		CreateRevision: rev,
		CreatedAt:      at,
	}

	if w.typ == domain.EventTypeUpdated {
		prev, err := bbolt.Get[internal.ConfigMeta](q, bucketMeta, key)
		if err != nil {
			return err
		}

		meta = prev
		meta.Version++
	}

	meta.ContentHash = computeHash([]byte(w.value))
	meta.Revision = rev
	meta.Lease = w.lease
	meta.UpdatedAt = at

	if err := bbolt.Put(q, bucketMeta, key, meta); err != nil {
		return err
	}

	if err := q.Bucket(bucketContent).Put(key, []byte(w.value)); err != nil {
		return err
	}

	return q.Bucket(bucketHistory).Put(historyKey("ns", w.path, rev), []byte(w.value))
}

func TestRepository_ReconcileRevisionRecords(t *testing.T) {
	t.Parallel()

	ref := func(path string) domain.KeyRef { return domain.KeyRef{Namespace: "ns", Path: path} }

	tests := []struct {
		name       string
		migrate    bool
		writes     []oldBinaryWrite
		want       RevisionRepair
		wantBounds domain.RevisionBounds
		// wantKVs is what a range reads, both at the current revision (from
		// records) and at revision 0 (from meta).
		wantKVs []*domain.KVPair
		// wantNewest is every key's newest revision record.
		wantNewest map[string]*domain.RevisionRecord
	}{
		{
			name:    "rollback updated, deleted and created keys",
			migrate: true,
			writes: []oldBinaryWrite{
				{typ: domain.EventTypeUpdated, path: "/a", value: "a5"},
				{typ: domain.EventTypeDeleted, path: "/b"},
				{typ: domain.EventTypeCreated, path: "/d", value: "d7", lease: 9},
			},
			want:       RevisionRepair{LegacyChanges: 3, Reseeded: 2, Tombstoned: 1, Compacted: 7},
			wantBounds: domain.RevisionBounds{Current: 7, Compacted: 7},
			wantKVs: []*domain.KVPair{
				{Namespace: "ns", Path: "/a", Value: []byte("a5"), CreateRevision: 1, ModRevision: 5, Version: 2},
				{Namespace: "ns", Path: "/c", Value: []byte("c1"), CreateRevision: 3, ModRevision: 3, Version: 1},
				{
					Namespace: "ns", Path: "/d", Value: []byte("d7"),
					CreateRevision: 7, ModRevision: 7, Version: 1, Lease: 9,
				},
			},
			wantNewest: map[string]*domain.RevisionRecord{
				"/a": {Key: ref("/a"), Rev: domain.Revision{Main: 5}, Value: []byte("a5"), Version: 2, CreateRev: 1},
				"/b": {
					Key: ref("/b"), Rev: domain.Revision{Main: 6}, Deleted: true,
					PrevRev: domain.Revision{Main: 4},
				},
				"/c": {Key: ref("/c"), Rev: domain.Revision{Main: 3}, Value: []byte("c1"), Version: 1, CreateRev: 3},
				"/d": {
					Key: ref("/d"), Rev: domain.Revision{Main: 7}, Value: []byte("d7"),
					Version: 1, CreateRev: 7, Lease: 9,
				},
			},
		},
		{
			name:    "delete with no changelog entry gets a revision of its own",
			migrate: true,
			writes: []oldBinaryWrite{
				{typ: domain.EventTypeUpdated, path: "/a", value: "a5"},
				{typ: domain.EventTypeDeleted, path: "/c", unlogged: true},
			},
			want:       RevisionRepair{LegacyChanges: 1, Reseeded: 1, Tombstoned: 1, Compacted: 7},
			wantBounds: domain.RevisionBounds{Current: 7, Compacted: 7},
			wantKVs: []*domain.KVPair{
				{Namespace: "ns", Path: "/a", Value: []byte("a5"), CreateRevision: 1, ModRevision: 5, Version: 2},
				{Namespace: "ns", Path: "/b", Value: []byte("b4"), CreateRevision: 2, ModRevision: 4, Version: 2},
			},
			wantNewest: map[string]*domain.RevisionRecord{
				"/a": {Key: ref("/a"), Rev: domain.Revision{Main: 5}, Value: []byte("a5"), Version: 2, CreateRev: 1},
				"/b": {
					Key: ref("/b"), Rev: domain.Revision{Main: 4}, Value: []byte("b4"),
					Version: 2, CreateRev: 2, PrevRev: domain.Revision{Main: 2},
				},
				"/c": {
					Key: ref("/c"), Rev: domain.Revision{Main: 7}, Deleted: true,
					PrevRev: domain.Revision{Main: 3},
				},
			},
		},
		{
			name:       "no old-binary writes after the migration",
			migrate:    true,
			wantBounds: domain.RevisionBounds{Current: 4, Compacted: 3},
			wantKVs: []*domain.KVPair{
				{Namespace: "ns", Path: "/a", Value: []byte("a1"), CreateRevision: 1, ModRevision: 1, Version: 1},
				{Namespace: "ns", Path: "/b", Value: []byte("b4"), CreateRevision: 2, ModRevision: 4, Version: 2},
				{Namespace: "ns", Path: "/c", Value: []byte("c1"), CreateRevision: 3, ModRevision: 3, Version: 1},
			},
			wantNewest: map[string]*domain.RevisionRecord{
				"/a": {Key: ref("/a"), Rev: domain.Revision{Main: 1}, Value: []byte("a1"), Version: 1, CreateRev: 1},
				"/b": {
					Key: ref("/b"), Rev: domain.Revision{Main: 4}, Value: []byte("b4"),
					Version: 2, CreateRev: 2, PrevRev: domain.Revision{Main: 2},
				},
				"/c": {Key: ref("/c"), Rev: domain.Revision{Main: 3}, Value: []byte("c1"), Version: 1, CreateRev: 3},
			},
		},
		{
			name:       "no migration marker",
			wantBounds: domain.RevisionBounds{Current: 4},
			wantKVs: []*domain.KVPair{
				{Namespace: "ns", Path: "/a", Value: []byte("a1"), CreateRevision: 1, ModRevision: 1, Version: 1},
				{Namespace: "ns", Path: "/b", Value: []byte("b4"), CreateRevision: 2, ModRevision: 4, Version: 2},
				{Namespace: "ns", Path: "/c", Value: []byte("c1"), CreateRevision: 3, ModRevision: 3, Version: 1},
			},
			wantNewest: map[string]*domain.RevisionRecord{
				"/a": {Key: ref("/a"), Rev: domain.Revision{Main: 1}, Value: []byte("a1"), Version: 1, CreateRev: 1},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, mgr := newReconcileRepo(t, tt.migrate)
			applyOldBinaryWrites(t, mgr, tt.writes)
			ctx := t.Context()

			repair, err := repo.ReconcileRevisionRecords(ctx)
			require.NoError(t, err)
			assert.Equal(t, tt.want, repair)

			bounds, err := repo.RevisionBounds(ctx)
			require.NoError(t, err)
			assert.Equal(t, tt.wantBounds, bounds)

			for _, at := range []int64{bounds.Current, 0} {
				kvs, more, err := repo.RangeQuery(ctx, domaintest.NamespaceKeyRange("ns"), 0, at, false)
				require.NoError(t, err)
				assert.False(t, more)
				assert.Equal(t, tt.wantKVs, kvs, "range at revision %d", at)
			}

			for path, want := range tt.wantNewest {
				records, err := repo.ListKeyRevisions(ctx, "ns", path)
				require.NoError(t, err)
				require.NotEmpty(t, records, path)
				assert.Equal(t, want, records[len(records)-1], path)
			}

			// A second run finds nothing to repair.
			again, err := repo.ReconcileRevisionRecords(ctx)
			require.NoError(t, err)
			assert.Zero(t, again)

			boundsAgain, err := repo.RevisionBounds(ctx)
			require.NoError(t, err)
			assert.Equal(t, bounds, boundsAgain)

			// A write after the repair links to the key's newest record.
			newest := tt.wantNewest["/a"]

			_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a-next"), domain.LeaseAssignment{})
			require.NoError(t, err)
			require.Equal(t, bounds.Current+1, rev)

			records, err := repo.ListKeyRevisions(ctx, "ns", "/a")
			require.NoError(t, err)
			require.NotEmpty(t, records)
			assert.Equal(t, &domain.RevisionRecord{
				Key:       ref("/a"),
				Rev:       domain.Revision{Main: rev},
				Value:     []byte("a-next"),
				Version:   newest.Version + 1,
				CreateRev: newest.CreateRev,
				PrevRev:   newest.Rev,
			}, records[len(records)-1])
		})
	}
}
