package config_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestRepository_ListRevisionRecords(t *testing.T) {
	t.Parallel()

	refA := domain.KeyRef{Namespace: "ns", Path: "/a"}
	refB := domain.KeyRef{Namespace: "ns", Path: "/b"}

	tests := []struct {
		name string
		// run performs the writes and returns the revision to list after and
		// the records that listing must return.
		run func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager) (int64, []*domain.RevisionRecord)
	}{
		{
			name: "one transaction's writes share a main revision, in the order made",
			run: func(
				t *testing.T,
				repo *configrepo.Repository,
				mgr pkgbbolt.Manager,
			) (int64, []*domain.RevisionRecord) {
				t.Helper()

				var main int64

				err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
					_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a1"), domain.LeaseAssignment{})
					if err != nil {
						return err
					}

					main = rev

					if _, _, err := repo.PutKey(
						ctx,
						"ns",
						"/b",
						[]byte("b1"),
						domain.LeaseAssignment{ID: 5},
					); err != nil {
						return err
					}

					if _, _, err := repo.PutKey(ctx, "ns", "/a", []byte("a2"), domain.LeaseAssignment{}); err != nil {
						return err
					}

					_, _, err = repo.DeleteRangeKeys(ctx, nsKey("/b"), false)

					return err
				})
				require.NoError(t, err)

				return main - 1, []*domain.RevisionRecord{
					{Key: refA, Rev: domain.Revision{Main: main}, Value: []byte("a1"), Version: 1, CreateRev: main},
					{
						Key:       refB,
						Rev:       domain.Revision{Main: main, Sub: 1},
						Value:     []byte("b1"),
						Version:   1,
						CreateRev: main,
						Lease:     5,
					},
					{
						Key:       refA,
						Rev:       domain.Revision{Main: main, Sub: 2},
						Value:     []byte("a2"),
						Version:   2,
						CreateRev: main,
						PrevRev:   domain.Revision{Main: main},
					},
					{
						Key:     refB,
						Rev:     domain.Revision{Main: main, Sub: 3},
						Deleted: true,
						PrevRev: domain.Revision{Main: main, Sub: 1},
					},
				}
			},
		},
		{
			name: "multi-key DeleteRange leaves one tombstone per key in key order",
			run: func(
				t *testing.T,
				repo *configrepo.Repository,
				_ pkgbbolt.Manager,
			) (int64, []*domain.RevisionRecord) {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("a"), domain.LeaseAssignment{})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(ctx, "ns", "/b", []byte("b"), domain.LeaseAssignment{})
				require.NoError(t, err)
				_, r3, err := repo.PutKey(ctx, "ns", "/c", []byte("c"), domain.LeaseAssignment{})
				require.NoError(t, err)

				_, rd, err := repo.DeleteRangeKeys(ctx, nsRange("/a", "/c"), false)
				require.NoError(t, err)

				return r3, []*domain.RevisionRecord{
					{Key: refA, Rev: domain.Revision{Main: rd}, Deleted: true, PrevRev: domain.Revision{Main: r1}},
					{
						Key:     refB,
						Rev:     domain.Revision{Main: rd, Sub: 1},
						Deleted: true,
						PrevRev: domain.Revision{Main: r2},
					},
				}
			},
		},
		{
			name: "put, delete, put starts a new generation",
			run: func(
				t *testing.T,
				repo *configrepo.Repository,
				_ pkgbbolt.Manager,
			) (int64, []*domain.RevisionRecord) {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{ID: 7})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(ctx, "ns", "/a", []byte("v2"), domain.LeaseAssignment{ID: 7})
				require.NoError(t, err)
				_, r3, err := repo.DeleteRangeKeys(ctx, nsKey("/a"), false)
				require.NoError(t, err)
				_, r4, err := repo.PutKey(ctx, "ns", "/a", []byte("v4"), domain.LeaseAssignment{ID: 9})
				require.NoError(t, err)

				return r1 - 1, []*domain.RevisionRecord{
					{
						Key:       refA,
						Rev:       domain.Revision{Main: r1},
						Value:     []byte("v1"),
						Version:   1,
						CreateRev: r1,
						Lease:     7,
					},
					{
						Key:       refA,
						Rev:       domain.Revision{Main: r2},
						Value:     []byte("v2"),
						Version:   2,
						CreateRev: r1,
						Lease:     7,
						PrevRev:   domain.Revision{Main: r1},
					},
					{Key: refA, Rev: domain.Revision{Main: r3}, Deleted: true, PrevRev: domain.Revision{Main: r2}},
					{
						Key:       refA,
						Rev:       domain.Revision{Main: r4},
						Value:     []byte("v4"),
						Version:   1,
						CreateRev: r4,
						Lease:     9,
						PrevRev:   domain.Revision{Main: r3},
					},
				}
			},
		},
		{
			name: "changes at or before since are left out",
			run: func(
				t *testing.T,
				repo *configrepo.Repository,
				_ pkgbbolt.Manager,
			) (int64, []*domain.RevisionRecord) {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(ctx, "ns", "/b", []byte("v2"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return r1, []*domain.RevisionRecord{
					{Key: refB, Rev: domain.Revision{Main: r2}, Value: []byte("v2"), Version: 1, CreateRev: r2},
				}
			},
		},
		{
			name: "nothing after since",
			run: func(
				t *testing.T,
				repo *configrepo.Repository,
				_ pkgbbolt.Manager,
			) (int64, []*domain.RevisionRecord) {
				t.Helper()

				_, r1, err := repo.PutKey(t.Context(), "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return r1, nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, mgr := newRepo(t)
			seedNamespace(t, nsr, "ns")

			since, want := tt.run(t, repo, mgr)

			bounds, err := repo.RevisionBounds(t.Context())
			require.NoError(t, err)

			got, err := repo.ListRevisionRecords(t.Context(), since, 100, false)
			require.NoError(t, err)
			assert.Equal(t, domain.RevisionPage{Bounds: bounds, Records: want}, got)
		})
	}
}

// TestRepository_ListRevisionRecords_LimitKeepsRevisionWhole pages over
//
//	r1    put /a
//	m     put /a, put /b, delete /c  (one transaction: subs 0, 1, 2)
//	r3    put /d
//
// and checks a limit inside revision m still returns all of m.
func TestRepository_ListRevisionRecords_LimitKeepsRevisionWhole(t *testing.T) {
	t.Parallel()

	repo, nsr, mgr := newRepo(t)
	ctx := t.Context()
	seedNamespace(t, nsr, "ns")

	_, r0, err := repo.PutKey(ctx, "ns", "/c", []byte("c"), domain.LeaseAssignment{})
	require.NoError(t, err)
	_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("a1"), domain.LeaseAssignment{})
	require.NoError(t, err)

	var m int64

	err = mgr.WithTx(ctx, func(ctx context.Context) error {
		_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a2"), domain.LeaseAssignment{})
		if err != nil {
			return err
		}

		m = rev

		if _, _, err := repo.PutKey(ctx, "ns", "/b", []byte("b"), domain.LeaseAssignment{}); err != nil {
			return err
		}

		_, _, err = repo.DeleteRangeKeys(ctx, nsKey("/c"), false)

		return err
	})
	require.NoError(t, err)

	_, r3, err := repo.PutKey(ctx, "ns", "/d", []byte("d"), domain.LeaseAssignment{})
	require.NoError(t, err)

	tests := []struct {
		name  string
		since int64
		limit int
		want  []domain.Revision
	}{
		{name: "limit ends before the transaction", since: r0, limit: 1, want: []domain.Revision{{Main: r1}}},
		{
			name:  "limit inside the transaction returns all of it",
			since: r0, limit: 2,
			want: []domain.Revision{{Main: r1}, {Main: m}, {Main: m, Sub: 1}, {Main: m, Sub: 2}},
		},
		{
			name:  "limit at the transaction's first change returns all of it",
			since: r1, limit: 1,
			want: []domain.Revision{{Main: m}, {Main: m, Sub: 1}, {Main: m, Sub: 2}},
		},
		{name: "next page resumes after the transaction", since: m, limit: 1, want: []domain.Revision{{Main: r3}}},
		{
			name:  "limit above the rest returns the rest",
			since: r0, limit: 100,
			want: []domain.Revision{{Main: r1}, {Main: m}, {Main: m, Sub: 1}, {Main: m, Sub: 2}, {Main: r3}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			page, err := repo.ListRevisionRecords(t.Context(), tt.since, tt.limit, false)
			require.NoError(t, err)

			got := make([]domain.Revision, 0, len(page.Records))
			for _, rec := range page.Records {
				got = append(got, rec.Rev)
			}

			assert.Equal(t, tt.want, got)
			assert.Equal(t, domain.RevisionBounds{Current: r3}, page.Bounds)
		})
	}
}

func TestRepository_ListRevisionRecords_Bounds(t *testing.T) {
	t.Parallel()

	repo, nsr, _ := newRepo(t)
	ctx := t.Context()

	empty, err := repo.ListRevisionRecords(ctx, 0, 10, false)
	require.NoError(t, err)
	assert.Equal(t, domain.RevisionPage{}, empty, "a fresh store has no history and no bounds")

	seedNamespace(t, nsr, "ns")

	_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
	require.NoError(t, err)
	_, r2, err := repo.PutKey(ctx, "ns", "/a", []byte("v2"), domain.LeaseAssignment{})
	require.NoError(t, err)

	// Migrating a store that already has records only compacts at the current
	// revision.
	_, err = repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)

	_, r3, err := repo.PutKey(ctx, "ns", "/a", []byte("v3"), domain.LeaseAssignment{})
	require.NoError(t, err)

	page, err := repo.ListRevisionRecords(ctx, r2, 10, false)
	require.NoError(t, err)

	ref := domain.KeyRef{Namespace: "ns", Path: "/a"}
	assert.Equal(t, domain.RevisionPage{
		Bounds: domain.RevisionBounds{Current: r3, Compacted: r2},
		Records: []*domain.RevisionRecord{{
			Key:       ref,
			Rev:       domain.Revision{Main: r3},
			Value:     []byte("v3"),
			Version:   3,
			CreateRev: r1,
			PrevRev:   domain.Revision{Main: r2},
		}},
	}, page)
}
