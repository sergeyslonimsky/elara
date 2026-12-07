package config_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
)

// changelogSummary is the part of a changelog entry these tests pin; the
// timestamp is wall-clock and the version is covered elsewhere.
type changelogSummary struct {
	Revision int64
	Type     domain.EventType
	Path     string
}

func summarizeChanges(entries []*domain.ChangelogEntry) []changelogSummary {
	out := make([]changelogSummary, 0, len(entries))
	for _, e := range entries {
		out = append(out, changelogSummary{Revision: e.Revision, Type: e.Type, Path: e.Path})
	}

	return out
}

// TestRepository_MultiKeyDelete_KeepsEveryChangelogEntry is a regression test
// for a multi-key delete recording only its last key in the changelog: every
// deleted key used to be written under the same 8-byte revision key, so each
// overwrote the previous one and a watcher replaying the revision saw a
// single DELETE.
//
// It deliberately uses only API that predates sub-revisions (PutKey,
// DeleteRangeKeys, DeleteKeys, ListChanges, CurrentRevisionValue), so it can be
// run against the storage code from before the fix.
func TestRepository_MultiKeyDelete_KeepsEveryChangelogEntry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		delete func(ctx context.Context, repo *configrepo.Repository) ([]*domain.KVPair, int64, error)
	}{
		{
			name: "DeleteRangeKeys",
			delete: func(ctx context.Context, repo *configrepo.Repository) ([]*domain.KVPair, int64, error) {
				return repo.DeleteRangeKeys(ctx, nsRange("/a", "/d"), false)
			},
		},
		{
			name: "DeleteKeys (lease revoke path)",
			delete: func(ctx context.Context, repo *configrepo.Repository) ([]*domain.KVPair, int64, error) {
				return repo.DeleteKeys(ctx, []domain.KeyRef{
					{Namespace: "ns", Path: "/a"},
					{Namespace: "ns", Path: "/b"},
					{Namespace: "ns", Path: "/c"},
				}, false)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, _ := newRepo(t)
			ctx := t.Context()
			seedNamespace(t, nsr, "ns")

			for _, path := range []string{"/a", "/b", "/c"} {
				_, _, err := repo.PutKey(ctx, "ns", path, []byte("v"), domain.LeaseAssignment{})
				require.NoError(t, err)
			}

			before, err := repo.CurrentRevisionValue(ctx)
			require.NoError(t, err)

			deleted, rev, err := tt.delete(ctx, repo)
			require.NoError(t, err)
			require.Len(t, deleted, 3)
			assert.Equal(t, before+1, rev, "the whole delete costs exactly one revision")

			after, err := repo.CurrentRevisionValue(ctx)
			require.NoError(t, err)
			assert.Equal(t, before+1, after)

			changes, err := repo.ListChanges(ctx, before, 100)
			require.NoError(t, err)
			assert.Equal(t, []changelogSummary{
				{Revision: rev, Type: domain.EventTypeDeleted, Path: "/a"},
				{Revision: rev, Type: domain.EventTypeDeleted, Path: "/b"},
				{Revision: rev, Type: domain.EventTypeDeleted, Path: "/c"},
			}, summarizeChanges(changes), "every deleted key keeps its own changelog entry, in key order")
		})
	}
}

func TestRepository_PutKey_SharesRevisionWithinTransaction(t *testing.T) {
	t.Parallel()

	repo, nsr, mgr := newRepo(t)
	ctx := t.Context()
	seedNamespace(t, nsr, "ns")

	// /b exists beforehand, so the transaction mixes a create and an update.
	_, _, err := repo.PutKey(ctx, "ns", "/b", []byte("old"), domain.LeaseAssignment{})
	require.NoError(t, err)

	before, err := repo.CurrentRevisionValue(ctx)
	require.NoError(t, err)

	var revs []int64

	err = mgr.WithTx(ctx, func(ctx context.Context) error {
		for _, path := range []string{"/a", "/b", "/c"} {
			_, rev, putErr := repo.PutKey(ctx, "ns", path, []byte("v"), domain.LeaseAssignment{})
			if putErr != nil {
				return putErr
			}

			revs = append(revs, rev)
		}

		return nil
	})
	require.NoError(t, err)

	want := before + 1
	assert.Equal(t, []int64{want, want, want}, revs, "every write of a transaction returns its one revision")

	after, err := repo.CurrentRevisionValue(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, after, "the transaction advances the revision by exactly one")

	kvs, _, err := repo.RangeQuery(ctx, nsRange("/a", "/d"), 0, 0, false)
	require.NoError(t, err)
	require.Len(t, kvs, 3)

	for _, kv := range kvs {
		assert.Equal(t, want, kv.ModRevision, "mod revision of %s", kv.Path)
	}

	assert.Equal(t, want, kvs[0].CreateRevision, "a key created in the transaction is created at its revision")
	assert.Equal(t, before, kvs[1].CreateRevision, "an updated key keeps its create revision")
	assert.Equal(t, want, kvs[2].CreateRevision)

	changes, err := repo.ListChanges(ctx, before, 100)
	require.NoError(t, err)
	assert.Equal(t, []changelogSummary{
		{Revision: want, Type: domain.EventTypeCreated, Path: "/a"},
		{Revision: want, Type: domain.EventTypeUpdated, Path: "/b"},
		{Revision: want, Type: domain.EventTypeCreated, Path: "/c"},
	}, summarizeChanges(changes), "changes keep the order they were made in")

	// Point-in-time reads find each key's own entry within the shared revision.
	for _, tc := range []struct {
		path string
		typ  domain.EventType
	}{
		{"/a", domain.EventTypeCreated},
		{"/b", domain.EventTypeUpdated},
		{"/c", domain.EventTypeCreated},
	} {
		entry, getErr := repo.GetAtRevision(ctx, tc.path, "ns", want)
		require.NoError(t, getErr)
		assert.Equal(t, tc.typ, entry.EventType, "event type of %s", tc.path)
		assert.Equal(t, "v", entry.Content)
	}
}

func TestRepository_WithTx_RollbackDoesNotAdvanceRevision(t *testing.T) {
	t.Parallel()

	repo, nsr, mgr := newRepo(t)
	ctx := t.Context()
	seedNamespace(t, nsr, "ns")

	_, _, err := repo.PutKey(ctx, "ns", "/seed", []byte("v"), domain.LeaseAssignment{})
	require.NoError(t, err)

	before, err := repo.CurrentRevisionValue(ctx)
	require.NoError(t, err)

	err = mgr.WithTx(ctx, func(ctx context.Context) error {
		if _, _, putErr := repo.PutKey(ctx, "ns", "/a", []byte("v"), domain.LeaseAssignment{}); putErr != nil {
			return putErr
		}

		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	after, err := repo.CurrentRevisionValue(ctx)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a rolled-back write leaves the revision where it was")

	changes, err := repo.ListChanges(ctx, before, 100)
	require.NoError(t, err)
	assert.Empty(t, changes, "a rolled-back write leaves no changelog entry")

	_, rev, err := repo.PutKey(ctx, "ns", "/b", []byte("v"), domain.LeaseAssignment{})
	require.NoError(t, err)
	assert.Equal(t, before+1, rev, "the next transaction takes the next revision")
}

func TestRepository_ListChanges_NeverSplitsARevision(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		limit     int
		wantPaths []string
	}{
		{
			name:      "limit below the revision's size returns the whole revision",
			limit:     1,
			wantPaths: []string{"/a", "/b", "/c"},
		},
		{
			name:      "limit inside the revision returns the whole revision",
			limit:     2,
			wantPaths: []string{"/a", "/b", "/c"},
		},
		{
			name:      "limit at the revision's end stops there",
			limit:     3,
			wantPaths: []string{"/a", "/b", "/c"},
		},
		{
			name:      "limit past the revision reaches the next one",
			limit:     4,
			wantPaths: []string{"/a", "/b", "/c", "/d"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, mgr := newRepo(t)
			ctx := t.Context()
			seedNamespace(t, nsr, "ns")

			before, err := repo.CurrentRevisionValue(ctx)
			require.NoError(t, err)

			err = mgr.WithTx(ctx, func(ctx context.Context) error {
				for _, path := range []string{"/a", "/b", "/c"} {
					_, _, putErr := repo.PutKey(ctx, "ns", path, []byte("v"), domain.LeaseAssignment{})
					if putErr != nil {
						return putErr
					}
				}

				return nil
			})
			require.NoError(t, err)

			_, _, err = repo.PutKey(ctx, "ns", "/d", []byte("v"), domain.LeaseAssignment{})
			require.NoError(t, err)

			changes, err := repo.ListChanges(ctx, before, tt.limit)
			require.NoError(t, err)

			paths := make([]string, 0, len(changes))
			for _, c := range changes {
				paths = append(paths, c.Path)
			}

			assert.Equal(t, tt.wantPaths, paths)
		})
	}
}
