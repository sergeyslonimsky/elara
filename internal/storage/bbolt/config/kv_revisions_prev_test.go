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

func TestRepository_ListRevisionRecords_WithPrev(t *testing.T) {
	t.Parallel()

	refA := domain.KeyRef{Namespace: "ns", Path: "/a"}
	refB := domain.KeyRef{Namespace: "ns", Path: "/b"}

	type prevMap = map[domain.Revision]*domain.RevisionRecord

	tests := []struct {
		name string
		// run performs the writes and returns the revision to list after and
		// the previous states that listing must resolve.
		run func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager) (int64, prevMap)
	}{
		{
			name: "put over an existing key has the earlier live record",
			run: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{ID: 7})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(ctx, "ns", "/a", []byte("v2"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return r1 - 1, prevMap{
					{Main: r2}: {
						Key: refA, Rev: domain.Revision{Main: r1}, Value: []byte("v1"),
						Version: 1, CreateRev: r1, Lease: 7,
					},
				}
			},
		},
		{
			name: "create has none",
			run: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()

				_, r1, err := repo.PutKey(t.Context(), "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return r1 - 1, prevMap{}
			},
		},
		{
			name: "delete has the live record it removed",
			run: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{ID: 4})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(ctx, "ns", "/a", []byte("v2"), domain.LeaseAssignment{ID: 4})
				require.NoError(t, err)
				_, r3, err := repo.DeleteRangeKeys(ctx, nsKey("/a"), false)
				require.NoError(t, err)

				return r2, prevMap{
					{Main: r3}: {
						Key: refA, Rev: domain.Revision{Main: r2}, Value: []byte("v2"),
						Version: 2, CreateRev: r1, Lease: 4, PrevRev: domain.Revision{Main: r1},
					},
				}
			},
		},
		{
			name: "recreate after a delete has none",
			run: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()
				ctx := t.Context()

				_, _, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
				require.NoError(t, err)
				_, r2, err := repo.DeleteRangeKeys(ctx, nsKey("/a"), false)
				require.NoError(t, err)
				_, _, err = repo.PutKey(ctx, "ns", "/a", []byte("v3"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return r2, prevMap{}
			},
		},
		{
			name: "put and delete of one key in a transaction both have the state before it",
			run: func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()

				_, r0, err := repo.PutKey(t.Context(), "ns", "/a", []byte("v0"), domain.LeaseAssignment{ID: 3})
				require.NoError(t, err)

				var m int64

				err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
					_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
					if err != nil {
						return err
					}

					m = rev

					_, _, err = repo.DeleteRangeKeys(ctx, nsKey("/a"), false)

					return err
				})
				require.NoError(t, err)

				before := &domain.RevisionRecord{
					Key: refA, Rev: domain.Revision{Main: r0}, Value: []byte("v0"),
					Version: 1, CreateRev: r0, Lease: 3,
				}

				return r0, prevMap{
					{Main: m}:         before,
					{Main: m, Sub: 1}: before,
				}
			},
		},
		{
			name: "three puts to one key in a transaction all have the state before it",
			run: func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()

				_, r0, err := repo.PutKey(t.Context(), "ns", "/a", []byte("v0"), domain.LeaseAssignment{})
				require.NoError(t, err)

				var m int64

				err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
					for i, v := range []string{"v1", "v2", "v3"} {
						_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte(v), domain.LeaseAssignment{})
						if err != nil {
							return err
						}

						if i == 0 {
							m = rev
						}
					}

					return nil
				})
				require.NoError(t, err)

				before := &domain.RevisionRecord{
					Key: refA, Rev: domain.Revision{Main: r0}, Value: []byte("v0"),
					Version: 1, CreateRev: r0,
				}

				return r0, prevMap{
					{Main: m}:         before,
					{Main: m, Sub: 1}: before,
					{Main: m, Sub: 2}: before,
				}
			},
		},
		{
			name: "a create then a put in one transaction have none",
			run: func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()

				var m int64

				err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
					_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
					if err != nil {
						return err
					}

					m = rev

					_, _, err = repo.PutKey(ctx, "ns", "/a", []byte("v2"), domain.LeaseAssignment{})

					return err
				})
				require.NoError(t, err)

				return m - 1, prevMap{}
			},
		},
		{
			name: "a transaction writing two keys resolves each key's own state",
			run: func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()

				_, r1, err := repo.PutKey(t.Context(), "ns", "/a", []byte("a1"), domain.LeaseAssignment{})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(t.Context(), "ns", "/b", []byte("b1"), domain.LeaseAssignment{ID: 8})
				require.NoError(t, err)

				var m int64

				err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
					_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a2"), domain.LeaseAssignment{})
					if err != nil {
						return err
					}

					m = rev

					_, _, err = repo.DeleteRangeKeys(ctx, nsKey("/b"), false)

					return err
				})
				require.NoError(t, err)

				return r2, prevMap{
					{Main: m}: {
						Key: refA, Rev: domain.Revision{Main: r1}, Value: []byte("a1"),
						Version: 1, CreateRev: r1,
					},
					{Main: m, Sub: 1}: {
						Key: refB, Rev: domain.Revision{Main: r2}, Value: []byte("b1"),
						Version: 1, CreateRev: r2, Lease: 8,
					},
				}
			},
		},
		{
			name: "a change at the compacted revision has none, one after it has",
			run: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager) (int64, prevMap) {
				t.Helper()
				ctx := t.Context()

				_, r1, err := repo.PutKey(ctx, "ns", "/a", []byte("v1"), domain.LeaseAssignment{})
				require.NoError(t, err)
				_, r2, err := repo.PutKey(ctx, "ns", "/a", []byte("v2"), domain.LeaseAssignment{})
				require.NoError(t, err)

				_, err = repo.MigrateRevisionRecords(ctx) // compacts at r2
				require.NoError(t, err)

				_, r3, err := repo.PutKey(ctx, "ns", "/a", []byte("v3"), domain.LeaseAssignment{})
				require.NoError(t, err)

				return r1, prevMap{
					{Main: r3}: {
						Key: refA, Rev: domain.Revision{Main: r2}, Value: []byte("v2"),
						Version: 2, CreateRev: r1, PrevRev: domain.Revision{Main: r1},
					},
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, mgr := newRepo(t)
			seedNamespace(t, nsr, "ns")

			since, want := tt.run(t, repo, mgr)

			page, err := repo.ListRevisionRecords(t.Context(), since, 100, true)
			require.NoError(t, err)
			require.NotEmpty(t, page.Records)
			assert.Equal(t, want, page.Prev)

			without, err := repo.ListRevisionRecords(t.Context(), since, 100, false)
			require.NoError(t, err)
			assert.Nil(t, without.Prev, "Prev is filled only when asked for")
			assert.Equal(t, page.Records, without.Records)
		})
	}
}
