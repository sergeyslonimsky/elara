package config_test

import (
	"context"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
)

func TestRepository_ListKeyRevisions(t *testing.T) {
	t.Parallel()

	ref := domain.KeyRef{Namespace: "ns", Path: "/a"}

	tests := []struct {
		name string
		// run performs the writes and returns the records they must leave.
		run func(t *testing.T, repo *configrepo.Repository) []*domain.RevisionRecord
	}{
		{
			name: "put, delete, put",
			run: func(t *testing.T, repo *configrepo.Repository) []*domain.RevisionRecord {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{ID: 7})
				require.NoError(t, err)
				_, r2, err := repo.DeleteRangeKeys(ctx, nsKey("/a"), false)
				require.NoError(t, err)
				_, r3, err := repo.PutKey(ctx, "ns", "/a", []byte("v3"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return []*domain.RevisionRecord{
					{
						Key:       ref,
						Rev:       domain.Revision{Main: r1},
						Value:     []byte("v1"),
						Version:   1,
						CreateRev: r1,
						Lease:     7,
					},
					{Key: ref, Rev: domain.Revision{Main: r2}, Deleted: true, PrevRev: domain.Revision{Main: r1}},
					{
						Key:       ref,
						Rev:       domain.Revision{Main: r3},
						Value:     []byte("v3"),
						Version:   1,
						CreateRev: r3,
						PrevRev:   domain.Revision{Main: r2},
					},
				}
			},
		},
		{
			name: "put, put",
			run: func(t *testing.T, repo *configrepo.Repository) []*domain.RevisionRecord {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(ctx, "ns", "/a", []byte("v2"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return []*domain.RevisionRecord{
					{Key: ref, Rev: domain.Revision{Main: r1}, Value: []byte("v1"), Version: 1, CreateRev: r1},
					{
						Key:       ref,
						Rev:       domain.Revision{Main: r2},
						Value:     []byte("v2"),
						Version:   2,
						CreateRev: r1,
						PrevRev:   domain.Revision{Main: r1},
					},
				}
			},
		},
		{
			name: "no writes",
			run: func(t *testing.T, _ *configrepo.Repository) []*domain.RevisionRecord {
				t.Helper()

				return nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, _ := newRepo(t)
			seedNamespace(t, nsr, "ns")

			want := tt.run(t, repo)

			got, err := repo.ListKeyRevisions(t.Context(), "ns", "/a")
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestRepository_ListKeyRevisions_OneTransactionSharesMain(t *testing.T) {
	t.Parallel()

	repo, nsr, mgr := newRepo(t)
	seedNamespace(t, nsr, "ns")

	before, err := repo.RevisionBounds(t.Context())
	require.NoError(t, err)

	var main int64

	err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
		_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a1"), domain.LeaseAssignment{})
		if err != nil {
			return err
		}

		main = rev

		if _, _, err := repo.PutKey(ctx, "ns", "/b", []byte("b1"), domain.LeaseAssignment{}); err != nil {
			return err
		}

		if _, _, err := repo.PutKey(ctx, "ns", "/a", []byte("a2"), domain.LeaseAssignment{}); err != nil {
			return err
		}

		_, _, err = repo.DeleteRangeKeys(ctx, nsKey("/b"), false)

		return err
	})
	require.NoError(t, err)

	refA := domain.KeyRef{Namespace: "ns", Path: "/a"}
	refB := domain.KeyRef{Namespace: "ns", Path: "/b"}

	gotA, err := repo.ListKeyRevisions(t.Context(), "ns", "/a")
	require.NoError(t, err)
	assert.Equal(t, []*domain.RevisionRecord{
		{Key: refA, Rev: domain.Revision{Main: main, Sub: 0}, Value: []byte("a1"), Version: 1, CreateRev: main},
		{
			Key:       refA,
			Rev:       domain.Revision{Main: main, Sub: 2},
			Value:     []byte("a2"),
			Version:   2,
			CreateRev: main,
			PrevRev:   domain.Revision{Main: main, Sub: 0},
		},
	}, gotA)

	gotB, err := repo.ListKeyRevisions(t.Context(), "ns", "/b")
	require.NoError(t, err)
	assert.Equal(t, []*domain.RevisionRecord{
		{Key: refB, Rev: domain.Revision{Main: main, Sub: 1}, Value: []byte("b1"), Version: 1, CreateRev: main},
		{
			Key:     refB,
			Rev:     domain.Revision{Main: main, Sub: 3},
			Deleted: true,
			PrevRev: domain.Revision{Main: main, Sub: 1},
		},
	}, gotB)

	after, err := repo.RevisionBounds(t.Context())
	require.NoError(t, err)
	assert.Equal(t, before.Current+1, after.Current, "one transaction allocates one main revision")
	assert.Equal(t, after.Current, main)
}

func TestRepository_DeleteKeys_WritesTombstonePerKey(t *testing.T) {
	t.Parallel()

	repo, nsr, _ := newRepo(t)
	ctx := t.Context()
	seedNamespace(t, nsr, "ns")

	_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("a"), domain.LeaseAssignment{ID: 3})
	require.NoError(t, err)
	_, r2, err := repo.PutKey(ctx, "ns", "/b", []byte("b"), domain.LeaseAssignment{ID: 3})
	require.NoError(t, err)

	refA := domain.KeyRef{Namespace: "ns", Path: "/a"}
	refB := domain.KeyRef{Namespace: "ns", Path: "/b"}

	_, rev, err := repo.DeleteKeys(ctx, []domain.KeyRef{refA, refB}, false)
	require.NoError(t, err)

	gotA, err := repo.ListKeyRevisions(ctx, "ns", "/a")
	require.NoError(t, err)
	require.Len(t, gotA, 2)
	assert.Equal(t, &domain.RevisionRecord{
		Key:     refA,
		Rev:     domain.Revision{Main: rev, Sub: 0},
		Deleted: true,
		PrevRev: domain.Revision{Main: r1},
	}, gotA[1])

	gotB, err := repo.ListKeyRevisions(ctx, "ns", "/b")
	require.NoError(t, err)
	require.Len(t, gotB, 2)
	assert.Equal(t, &domain.RevisionRecord{
		Key:     refB,
		Rev:     domain.Revision{Main: rev, Sub: 1},
		Deleted: true,
		PrevRev: domain.Revision{Main: r2},
	}, gotB[1])
}

func TestRepository_ListKeyRevisions_UIPath(t *testing.T) {
	t.Parallel()

	repo, nsr, _ := newRepo(t)
	ctx := t.Context()
	seedNamespace(t, nsr, "ns")

	require.NoError(t, repo.Create(ctx, newTestConfig("ns", "/a", "v1")))
	cfg, err := repo.Get(ctx, "/a", "ns")
	require.NoError(t, err)

	r1 := cfg.Revision

	cfg.Content = "v2"
	require.NoError(t, repo.Update(ctx, cfg))
	cfg, err = repo.Get(ctx, "/a", "ns")
	require.NoError(t, err)

	r2 := cfg.Revision
	assert.Equal(t, r1, cfg.CreateRevision)

	r3, err := repo.Delete(ctx, "/a", "ns")
	require.NoError(t, err)

	ref := domain.KeyRef{Namespace: "ns", Path: "/a"}

	got, err := repo.ListKeyRevisions(ctx, "ns", "/a")
	require.NoError(t, err)
	assert.Equal(t, []*domain.RevisionRecord{
		{Key: ref, Rev: domain.Revision{Main: r1}, Value: []byte("v1"), Version: 1, CreateRev: r1},
		{
			Key:       ref,
			Rev:       domain.Revision{Main: r2},
			Value:     []byte("v2"),
			Version:   2,
			CreateRev: r1,
			PrevRev:   domain.Revision{Main: r1},
		},
		{Key: ref, Rev: domain.Revision{Main: r3}, Deleted: true, PrevRev: domain.Revision{Main: r2}},
	}, got)

	hist, err := repo.GetConfigHistory(ctx, "/a", "ns", 100)
	require.NoError(t, err)

	type summary struct {
		Revision int64
		Content  string
	}

	sums := make([]summary, 0, len(hist))
	for _, h := range hist {
		sums = append(sums, summary{h.Revision, h.Content})
	}

	sort.Slice(sums, func(i, j int) bool { return sums[i].Revision < sums[j].Revision })
	assert.Equal(t, []summary{{r1, "v1"}, {r2, "v2"}}, sums, "the tombstone is not a history entry")

	entry, err := repo.GetAtRevision(ctx, "/a", "ns", r3)
	require.NoError(t, err)
	assert.Equal(t, r2, entry.Revision)
	assert.Equal(t, "v2", entry.Content)
}

// TestRepository_GetAtRevision_AcrossDelete pins the Web UI's point-in-time
// read across a key's generations: a delete answers the value before it, and a
// revision before the key's first put has nothing to answer.
func TestRepository_GetAtRevision_AcrossDelete(t *testing.T) {
	t.Parallel()

	repo, nsr, _ := newRepo(t)
	ctx := t.Context()
	seedNamespace(t, nsr, "ns")

	_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
	require.NoError(t, err)
	_, r2, err := repo.DeleteRangeKeys(ctx, nsKey("/a"), false)
	require.NoError(t, err)
	_, r3, err := repo.PutKey(ctx, "ns", "/a", []byte("v3"), domain.LeaseAssignment{})
	require.NoError(t, err)

	tests := []struct {
		name     string
		revision int64
		errIs    error
		wantRev  int64
		want     string
	}{
		{name: "before the first put", revision: r1 - 1, errIs: storage.ErrResourceNotFound},
		{name: "first put", revision: r1, wantRev: r1, want: "v1"},
		{name: "delete keeps the value before it", revision: r2, wantRev: r1, want: "v1"},
		{name: "second put", revision: r3, wantRev: r3, want: "v3"},
		{name: "after the last write", revision: r3 + 10, wantRev: r3, want: "v3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := repo.GetAtRevision(t.Context(), "/a", "ns", tt.revision)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantRev, got.Revision)
			assert.Equal(t, tt.want, got.Content)
		})
	}
}

func TestRepository_RevisionBounds(t *testing.T) {
	t.Parallel()

	repo, nsr, mgr := newRepo(t)
	ctx := t.Context()

	bounds, err := repo.RevisionBounds(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.RevisionBounds{}, bounds, "a fresh store has no revisions")

	seedNamespace(t, nsr, "ns")

	_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
	require.NoError(t, err)
	_, rev2, err := repo.PutKey(ctx, "ns", "/b", []byte("v1"), domain.LeaseAssignment{})
	require.NoError(t, err)
	require.Greater(t, rev2, rev)

	bounds, err = repo.RevisionBounds(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.RevisionBounds{Current: rev2, Compacted: 0}, bounds)

	err = mgr.WithTx(ctx, func(ctx context.Context) error {
		_, inTx, err := repo.PutKey(ctx, "ns", "/c", []byte("v1"), domain.LeaseAssignment{})
		if err != nil {
			return err
		}

		got, err := repo.RevisionBounds(ctx)
		if err != nil {
			return err
		}

		assert.Equal(t, domain.RevisionBounds{Current: inTx}, got, "the uncommitted revision is visible in the tx")

		return nil
	})
	require.NoError(t, err)
}
