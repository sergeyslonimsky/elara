package config

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// longPath is a path in namespace "ns" whose config key fits bbolt's key size
// limit exactly while its record keys exceed it by 17 bytes.
func longPath() string {
	return "/" + strings.Repeat("a", maxBoltKeySize-len("ns")-2)
}

// seedUnrecordableKey writes path into meta and content at the next revision,
// as a binary from before keys were checked against the record key size did,
// without the value-only history row, whose key would not fit either.
func seedUnrecordableKey(t *testing.T, mgr *bbolt.DBManager, path, value string) int64 {
	t.Helper()

	var rev int64

	err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
		q := mgr.GetQuerier(ctx)
		sys := q.Bucket(bucketSys)
		rev = keyenc.ParseRevision(sys.Get([]byte(sysRevisionKeyName))) + 1
		key := configKey("ns", path)
		now := time.Now()

		meta := internal.ConfigMeta{
			ContentHash:    computeHash([]byte(value)),
			Format:         string(domain.FormatJSON),
			Version:        1,
			Revision:       rev,
			CreateRevision: rev,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if err := bbolt.Put(q, bucketMeta, key, meta); err != nil {
			return err
		}

		if err := q.Bucket(bucketContent).Put(key, []byte(value)); err != nil {
			return err
		}

		entry := internal.ChangelogEntry{Type: int(domain.EventTypeCreated), Version: rev, Timestamp: now}
		entry.SetKey(domain.KeyRef{Namespace: "ns", Path: path})

		if err := bbolt.Put(q, bucketChangelog, changelogKey(domain.Revision{Main: rev}), entry); err != nil {
			return err
		}

		return sys.Put([]byte(sysRevisionKeyName), keyenc.RevisionBytes(rev))
	})
	require.NoError(t, err)

	return rev
}

// TestRepository_WriteRefusesUnrecordableKey is the regression for a value
// stored under a key its revision records cannot use: a path with NUL, whose
// records would sort among another key's, or a key too long for a record key.
// Every write path refuses it as a validation error and writes nothing.
func TestRepository_WriteRefusesUnrecordableKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		path    string
		write   func(t *testing.T, repo *Repository, path string) error
		wantErr string
	}{
		{
			name: "etcd put of a key too long for a record key",
			path: longPath(),
			write: func(t *testing.T, repo *Repository, path string) error {
				t.Helper()

				_, _, err := repo.PutKey(t.Context(), "ns", path, []byte("v"), domain.LeaseAssignment{})

				return err
			},
			wantErr: "namespace and path are 17 bytes too long",
		},
		{
			name: "create of a key too long for a record key",
			path: longPath(),
			write: func(t *testing.T, repo *Repository, path string) error {
				t.Helper()

				return repo.Create(t.Context(), &domain.Config{
					Path: path, Namespace: "ns", Content: "v", Format: domain.FormatJSON,
				})
			},
			wantErr: "namespace and path are 17 bytes too long",
		},
		{
			name: "create of a path with NUL",
			path: "/a\x00b",
			write: func(t *testing.T, repo *Repository, path string) error {
				t.Helper()

				return repo.Create(t.Context(), &domain.Config{
					Path: path, Namespace: "ns", Content: "v", Format: domain.FormatJSON,
				})
			},
			wantErr: "path must not contain NUL bytes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, _ := newReconcileRepo(t, false)

			before, err := repo.CurrentRevision(t.Context())
			require.NoError(t, err)

			err = tt.write(t, repo, tt.path)
			require.ErrorContains(t, err, tt.wantErr)
			assert.True(t, domain.IsValidationError(err), "a validation error: %v", err)

			after, err := repo.CurrentRevision(t.Context())
			require.NoError(t, err)
			assert.Equal(t, before, after, "no revision is spent")

			_, err = repo.Get(t.Context(), tt.path, "ns")
			require.Error(t, err, "nothing is stored")

			records, err := repo.ListKeyRevisions(t.Context(), "ns", tt.path)
			require.NoError(t, err)
			assert.Empty(t, records)
		})
	}
}

// TestRepository_LegacyNULKey covers a path with NUL written before NUL was
// refused: it migrates to records, a value can no longer be stored under it,
// and deleting it still records its tombstone.
func TestRepository_LegacyNULKey(t *testing.T) {
	t.Parallel()

	const path = "/a\x00b"

	tests := []struct {
		name string
		// change acts on the migrated legacy key; it returns the revision of
		// a delete, zero otherwise.
		change func(t *testing.T, repo *Repository) (int64, error)
		// wantErr is set for a refused change; otherwise the change is a
		// delete that must leave the key's tombstone.
		wantErr string
	}{
		{
			name: "update is refused",
			change: func(t *testing.T, repo *Repository) (int64, error) {
				t.Helper()

				cfg, err := repo.Get(t.Context(), path, "ns")
				require.NoError(t, err)

				cfg.Content = "changed"

				return 0, repo.Update(t.Context(), cfg)
			},
			wantErr: "path must not contain NUL bytes",
		},
		{
			name: "etcd put is refused",
			change: func(t *testing.T, repo *Repository) (int64, error) {
				t.Helper()

				_, _, err := repo.PutKey(t.Context(), "ns", path, []byte("changed"), domain.LeaseAssignment{})

				return 0, err
			},
			wantErr: "path must not contain NUL bytes",
		},
		{
			name: "delete writes its tombstone",
			change: func(t *testing.T, repo *Repository) (int64, error) {
				t.Helper()

				return repo.Delete(t.Context(), path, "ns")
			},
		},
		{
			name: "etcd delete writes its tombstone",
			change: func(t *testing.T, repo *Repository) (int64, error) {
				t.Helper()

				ref := domain.KeyRef{Namespace: "ns", Path: path}
				_, rev, err := repo.DeleteRangeKeys(t.Context(), domaintest.SingleKeyRange(ref), false)

				return rev, err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, mgr := newReconcileRepo(t, false)
			applyOldBinaryWrites(t, mgr, []oldBinaryWrite{{typ: domain.EventTypeCreated, path: path, value: "nul"}})

			_, err := repo.MigrateRevisionRecords(t.Context())
			require.NoError(t, err)

			rev, err := tt.change(t, repo)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.True(t, domain.IsValidationError(err), "a validation error: %v", err)

				cfg, err := repo.Get(t.Context(), path, "ns")
				require.NoError(t, err)
				assert.Equal(t, "nul", cfg.Content, "the stored value is unchanged")

				return
			}

			require.NoError(t, err)

			records, err := repo.ListKeyRevisions(t.Context(), "ns", path)
			require.NoError(t, err)
			assert.Equal(t, []*domain.RevisionRecord{
				{
					Key:       domain.KeyRef{Namespace: "ns", Path: path},
					Rev:       domain.Revision{Main: 5},
					Value:     []byte("nul"),
					Version:   1,
					CreateRev: 5,
				},
				{
					Key:     domain.KeyRef{Namespace: "ns", Path: path},
					Rev:     domain.Revision{Main: rev},
					Deleted: true,
					PrevRev: domain.Revision{Main: 5},
				},
			}, records)
		})
	}
}

// TestRepository_UnrecordableLegacyKey is the regression for a store holding a
// key too long for a record key, written before keys were checked: the
// migration and the reconcile pass skip it instead of failing, its current
// state stays readable, and deleting it works without a tombstone.
func TestRepository_UnrecordableLegacyKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		delete func(t *testing.T, repo *Repository, path string) error
	}{
		{
			name: "UI delete",
			delete: func(t *testing.T, repo *Repository, path string) error {
				t.Helper()

				_, err := repo.Delete(t.Context(), path, "ns")

				return err
			},
		},
		{
			name: "etcd delete",
			delete: func(t *testing.T, repo *Repository, path string) error {
				t.Helper()

				ref := domain.KeyRef{Namespace: "ns", Path: path}
				_, _, err := repo.DeleteRangeKeys(t.Context(), domaintest.SingleKeyRange(ref), false)

				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			path := longPath()

			repo, mgr := newReconcileRepo(t, false)
			seedUnrecordableKey(t, mgr, path, "long")

			_, err := repo.MigrateRevisionRecords(ctx)
			require.NoError(t, err, "the migration skips the key")

			_, err = repo.ReconcileRevisionRecords(ctx)
			require.NoError(t, err, "the reconcile pass skips the key")

			records, err := repo.ListKeyRevisions(ctx, "ns", path)
			require.NoError(t, err)
			assert.Empty(t, records, "no record is seeded for the key")

			cfg, err := repo.Get(ctx, path, "ns")
			require.NoError(t, err)
			assert.Equal(t, "long", cfg.Content, "the current state stays readable")

			require.NoError(t, tt.delete(t, repo, path))

			_, err = repo.Get(ctx, path, "ns")
			require.Error(t, err, "the key is gone")

			records, err = repo.ListKeyRevisions(ctx, "ns", path)
			require.NoError(t, err)
			assert.Empty(t, records, "no tombstone is written for a key without records")

			_, err = repo.ListRevisionRecords(ctx, 0, 1000, false)
			require.NoError(t, err, "the changelog stays listable")
		})
	}
}

// TestRepository_ReadsMergeRecordsWithLaterLegacyRows is the regression for a
// downgrade: a binary that predates records wrote value-only `history` rows
// after the key's records, and reconciliation seeded a record for the last of
// them only. Point-in-time reads and the UI history take the later of record
// and row, so the rows in between are not shadowed by the older record.
func TestRepository_ReadsMergeRecordsWithLaterLegacyRows(t *testing.T) {
	t.Parallel()

	// newReconcileRepo leaves /b with records b1@2 and b4@4; the old binary
	// then writes b5@5 and b6@6, and reconciliation seeds a record for b6@6.
	repo, mgr := newReconcileRepo(t, true)
	applyOldBinaryWrites(t, mgr, []oldBinaryWrite{
		{typ: domain.EventTypeUpdated, path: "/b", value: "b5"},
		{typ: domain.EventTypeUpdated, path: "/b", value: "b6"},
	})

	_, err := repo.ReconcileRevisionRecords(t.Context())
	require.NoError(t, err)

	records, err := repo.ListKeyRevisions(t.Context(), "ns", "/b")
	require.NoError(t, err)
	require.Equal(t, []int64{2, 4, 6}, recordMainsOf(records), "fixture sanity")

	tests := []struct {
		rev  int64
		want string
	}{
		{rev: 2, want: "b1"},
		{rev: 3, want: "b1"},
		{rev: 4, want: "b4"},
		{rev: 5, want: "b5"},
		{rev: 6, want: "b6"},
	}

	for _, tt := range tests {
		entry, err := repo.GetAtRevision(t.Context(), "/b", "ns", tt.rev)
		require.NoError(t, err, "revision %d", tt.rev)
		assert.Equal(t, tt.want, entry.Content, "value at revision %d", tt.rev)
	}

	hist, err := repo.GetConfigHistory(t.Context(), "/b", "ns", 100)
	require.NoError(t, err)

	got := map[int64]string{}
	for _, h := range hist {
		_, dup := got[h.Revision]
		assert.False(t, dup, "revision %d is listed once", h.Revision)

		got[h.Revision] = h.Content
	}

	assert.Equal(t, map[int64]string{2: "b1", 4: "b4", 5: "b5", 6: "b6"}, got)
}
