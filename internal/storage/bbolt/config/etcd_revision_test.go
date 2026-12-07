package config_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
)

// changeSummary is the part of a listed change these tests pin: its main
// revision, its key, and what it did — a delete, a create (version 1) or an
// update.
type changeSummary struct {
	Revision int64
	Type     domain.EventType
	Path     string
}

// listChangesSince lists the changes committed after since, in commit order,
// through ListRevisionRecords — the changelog-driven listing a watch replays.
func listChangesSince(t *testing.T, repo *configrepo.Repository, since int64) []changeSummary {
	t.Helper()

	page, err := repo.ListRevisionRecords(t.Context(), since, 100, false)
	require.NoError(t, err)

	out := make([]changeSummary, 0, len(page.Records))
	for _, rec := range page.Records {
		typ := domain.EventTypeUpdated

		switch {
		case rec.Deleted:
			typ = domain.EventTypeDeleted
		case rec.Version == 1:
			typ = domain.EventTypeCreated
		}

		out = append(out, changeSummary{Revision: rec.Rev.Main, Type: typ, Path: rec.Key.Path})
	}

	return out
}

// TestRepository_MultiKeyDelete_KeepsEveryChangelogEntry is a regression test
// for a multi-key delete recording only its last key in the changelog: every
// deleted key used to be written under the same 8-byte revision key, so each
// overwrote the previous one and a watcher replaying the revision saw a
// single DELETE.
//
// The changes are observed through ListRevisionRecords, which walks the
// changelog in commit order: a lost changelog entry is a lost record there.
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

			assert.Equal(t, []changeSummary{
				{Revision: rev, Type: domain.EventTypeDeleted, Path: "/a"},
				{Revision: rev, Type: domain.EventTypeDeleted, Path: "/b"},
				{Revision: rev, Type: domain.EventTypeDeleted, Path: "/c"},
			}, listChangesSince(t, repo, before), "every deleted key keeps its own changelog entry, in key order")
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

	assert.Equal(t, []changeSummary{
		{Revision: want, Type: domain.EventTypeCreated, Path: "/a"},
		{Revision: want, Type: domain.EventTypeUpdated, Path: "/b"},
		{Revision: want, Type: domain.EventTypeCreated, Path: "/c"},
	}, listChangesSince(t, repo, before), "changes keep the order they were made in")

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

	assert.Empty(t, listChangesSince(t, repo, before), "a rolled-back write leaves no changelog entry")

	_, rev, err := repo.PutKey(ctx, "ns", "/b", []byte("v"), domain.LeaseAssignment{})
	require.NoError(t, err)
	assert.Equal(t, before+1, rev, "the next transaction takes the next revision")
}
