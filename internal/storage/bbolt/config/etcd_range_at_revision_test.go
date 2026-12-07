package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
)

// rangeAtRevisionQuery is one RangeQuery call and the answer etcd would give.
type rangeAtRevisionQuery struct {
	name     string
	kr       domain.KeyRange
	limit    int64
	revision int64
	keysOnly bool
	want     []*domain.KVPair
	wantMore bool
}

// nsKV is the pair key /path of namespace "ns" had at some revision.
func nsKV(path, value string, createRev, modRev, version, lease int64) *domain.KVPair {
	var v []byte
	if value != "" {
		v = []byte(value)
	}

	return &domain.KVPair{
		Namespace:      "ns",
		Path:           path,
		Value:          v,
		CreateRevision: createRev,
		ModRevision:    modRev,
		Version:        version,
		Lease:          lease,
	}
}

func mustPutAt(t *testing.T, repo *configrepo.Repository, path, value string, lease domain.LeaseAssignment) int64 {
	t.Helper()

	_, rev, err := repo.PutKey(t.Context(), "ns", path, []byte(value), lease)
	require.NoError(t, err)

	return rev
}

func mustDeleteAt(t *testing.T, repo *configrepo.Repository, kr domain.KeyRange) int64 {
	t.Helper()

	_, rev, err := repo.DeleteRangeKeys(t.Context(), kr, false)
	require.NoError(t, err)

	return rev
}

// TestRepository_RangeQuery_AtRevisionHistory pins that a read at revision R
// answers with the key space exactly as it was at R: keys deleted after R are
// still there, keys created after R are not, and every field — value,
// version, create/mod revision and lease — is the one the key had at R.
func TestRepository_RangeQuery_AtRevisionHistory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// run writes the history and returns the reads to make against it.
		run func(t *testing.T, repo *configrepo.Repository) []rangeAtRevisionQuery
	}{
		{
			name: "two puts, then a delete",
			run: func(t *testing.T, repo *configrepo.Repository) []rangeAtRevisionQuery {
				t.Helper()

				r1 := mustPutAt(t, repo, "/a", "v1", domain.LeaseAssignment{})
				r2 := mustPutAt(t, repo, "/a", "v2", domain.LeaseAssignment{})
				r3 := mustDeleteAt(t, repo, nsKey("/a"))

				return []rangeAtRevisionQuery{
					{
						name:     "at r1",
						kr:       nsKey("/a"),
						revision: r1,
						want:     []*domain.KVPair{nsKV("/a", "v1", r1, r1, 1, 0)},
					},
					{
						name:     "at r2",
						kr:       nsKey("/a"),
						revision: r2,
						want:     []*domain.KVPair{nsKV("/a", "v2", r1, r2, 2, 0)},
					},
					{name: "at r3", kr: nsKey("/a"), revision: r3, want: nil},
				}
			},
		},
		{
			name: "put, delete, put",
			run: func(t *testing.T, repo *configrepo.Repository) []rangeAtRevisionQuery {
				t.Helper()

				r1 := mustPutAt(t, repo, "/a", "old1", domain.LeaseAssignment{})
				r2 := mustPutAt(t, repo, "/a", "old2", domain.LeaseAssignment{})
				r3 := mustDeleteAt(t, repo, nsKey("/a"))
				// An unrelated write moves the revision on while /a is absent.
				r4 := mustPutAt(t, repo, "/other", "x", domain.LeaseAssignment{})
				r5 := mustPutAt(t, repo, "/a", "new", domain.LeaseAssignment{})

				return []rangeAtRevisionQuery{
					{
						name:     "before the delete: old generation",
						kr:       nsKey("/a"),
						revision: r2,
						want:     []*domain.KVPair{nsKV("/a", "old2", r1, r2, 2, 0)},
					},
					{name: "at the delete: absent", kr: nsKey("/a"), revision: r3, want: nil},
					{name: "between delete and re-put: absent", kr: nsKey("/a"), revision: r4, want: nil},
					{
						name:     "at the re-put: new generation",
						kr:       nsKey("/a"),
						revision: r5,
						want:     []*domain.KVPair{nsKV("/a", "new", r5, r5, 1, 0)},
					},
				}
			},
		},
		{
			name: "lease detached after R",
			run: func(t *testing.T, repo *configrepo.Repository) []rangeAtRevisionQuery {
				t.Helper()

				r1 := mustPutAt(t, repo, "/a", "v1", domain.LeaseAssignment{ID: 77})
				r2 := mustPutAt(t, repo, "/a", "v2", domain.LeaseAssignment{})
				r3 := mustPutAt(t, repo, "/a", "v3", domain.LeaseAssignment{ID: 88})

				return []rangeAtRevisionQuery{
					{
						name:     "at r1",
						kr:       nsKey("/a"),
						revision: r1,
						want:     []*domain.KVPair{nsKV("/a", "v1", r1, r1, 1, 77)},
					},
					{
						name:     "at r2",
						kr:       nsKey("/a"),
						revision: r2,
						want:     []*domain.KVPair{nsKV("/a", "v2", r1, r2, 2, 0)},
					},
					{
						name:     "at r3",
						kr:       nsKey("/a"),
						revision: r3,
						want:     []*domain.KVPair{nsKV("/a", "v3", r1, r3, 3, 88)},
					},
				}
			},
		},
		{
			name: "prefix with limit over live and deleted keys",
			run: func(t *testing.T, repo *configrepo.Repository) []rangeAtRevisionQuery {
				t.Helper()

				ra := mustPutAt(t, repo, "/p/a", "a", domain.LeaseAssignment{})
				rb := mustPutAt(t, repo, "/p/b", "b", domain.LeaseAssignment{})
				rc := mustPutAt(t, repo, "/p/c", "c", domain.LeaseAssignment{})
				rd := mustPutAt(t, repo, "/p/d", "d", domain.LeaseAssignment{})
				// Created after R: must not appear at R.
				re := mustPutAt(t, repo, "/p/aa", "aa", domain.LeaseAssignment{})
				mustDeleteAt(t, repo, nsKey("/p/a"))
				cur := mustDeleteAt(t, repo, nsKey("/p/c"))

				prefix := nsRange("/p/", "/p0")
				all := []*domain.KVPair{
					nsKV("/p/a", "a", ra, ra, 1, 0),
					nsKV("/p/b", "b", rb, rb, 1, 0),
					nsKV("/p/c", "c", rc, rc, 1, 0),
					nsKV("/p/d", "d", rd, rd, 1, 0),
				}

				return []rangeAtRevisionQuery{
					{name: "limit 2 at R", kr: prefix, limit: 2, revision: rd, want: all[:2], wantMore: true},
					{name: "limit 4 at R: no more", kr: prefix, limit: 4, revision: rd, want: all},
					{name: "no limit at R", kr: prefix, revision: rd, want: all},
					{
						name:     "no limit at the create of /p/aa",
						kr:       prefix,
						revision: re,
						want: []*domain.KVPair{
							all[0],
							nsKV("/p/aa", "aa", re, re, 1, 0),
							all[1],
							all[2],
							all[3],
						},
					},
					{
						name:     "at the current revision",
						kr:       prefix,
						revision: cur,
						want: []*domain.KVPair{
							nsKV("/p/aa", "aa", re, re, 1, 0),
							all[1],
							all[3],
						},
					},
					{
						name: "latest (revision 0)",
						kr:   prefix,
						want: []*domain.KVPair{
							nsKV("/p/aa", "aa", re, re, 1, 0),
							all[1],
							all[3],
						},
					},
				}
			},
		},
		{
			name: "keys only at R",
			run: func(t *testing.T, repo *configrepo.Repository) []rangeAtRevisionQuery {
				t.Helper()

				r1 := mustPutAt(t, repo, "/a", "v1", domain.LeaseAssignment{ID: 5})
				r2 := mustPutAt(t, repo, "/a", "v2", domain.LeaseAssignment{ID: 5})
				mustPutAt(t, repo, "/a", "v3", domain.LeaseAssignment{})
				mustDeleteAt(t, repo, nsKey("/a"))

				return []rangeAtRevisionQuery{
					{
						name:     "at r2",
						kr:       nsKey("/a"),
						revision: r2,
						keysOnly: true,
						want:     []*domain.KVPair{nsKV("/a", "", r1, r2, 2, 5)},
					},
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, _ := newRepo(t)
			seedNamespace(t, nsr, "ns")

			for _, q := range tt.run(t, repo) {
				t.Run(q.name, func(t *testing.T) {
					t.Parallel()

					got, more, err := repo.RangeQuery(t.Context(), q.kr, q.limit, q.revision, q.keysOnly)
					require.NoError(t, err)
					assert.Equal(t, q.want, got)
					assert.Equal(t, q.wantMore, more)
				})
			}
		})
	}
}
