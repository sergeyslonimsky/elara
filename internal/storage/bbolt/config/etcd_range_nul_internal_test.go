package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
)

// TestRepository_RangeQuery_AtRevisionAroundConsecutiveNUL is the regression
// for legacy paths that continue a key with two NULs: the records of
// "/a\x00\x00b" sort among those of "/a", and those of "/a\x00\x00" even sort
// before them, so a cursor that seeks past one key's records skips the other.
// Every key that exists at the revision read must be listed once, in etcd key
// order, and /a with the record it had at that revision.
func TestRepository_RangeQuery_AtRevisionAroundConsecutiveNUL(t *testing.T) {
	t.Parallel()

	nsRef := func(path string) domain.KeyRef { return domain.KeyRef{Namespace: "ns", Path: path} }

	type namedRange struct {
		name string
		kr   domain.KeyRange
	}

	type read struct {
		kr   namedRange
		rev  int64
		want []string
	}

	var (
		namespace = namedRange{"namespace", domaintest.NamespaceKeyRange("ns")}
		// underA is the prefix range of "/a": every key from /a up to /b.
		underA = namedRange{"[/a, /b)", domaintest.KeyRangeBetween(nsRef("/a"), nsRef("/b"))}
		// pastA starts right after /a, where its NUL extensions begin.
		pastA = namedRange{"[/a NUL, /c)", domaintest.KeyRangeBetween(nsRef("/a\x00"), nsRef("/c"))}
	)

	tests := []struct {
		name string
		// writes are made by a binary from before NUL was refused in paths,
		// from revision 5 on, then migrated to records.
		writes []oldBinaryWrite
		// rewriteA puts /a once more after the migration, at wantRewriteRev.
		rewriteA       bool
		wantRewriteRev int64
		reads          []read
	}{
		{
			name:   `/a\x00\x00b alone`,
			writes: []oldBinaryWrite{{typ: domain.EventTypeCreated, path: "/a\x00\x00b", value: "nul"}},
			reads: []read{
				{kr: namespace, rev: 5, want: []string{"/a", "/a\x00\x00b", "/b", "/c"}},
				{kr: namespace, rev: 4, want: []string{"/a", "/b", "/c"}},
				{kr: underA, rev: 5, want: []string{"/a", "/a\x00\x00b"}},
				{kr: pastA, rev: 5, want: []string{"/a\x00\x00b", "/b"}},
			},
		},
		{
			name:   `/a\x00\x00 alone`,
			writes: []oldBinaryWrite{{typ: domain.EventTypeCreated, path: "/a\x00\x00", value: "nul"}},
			reads: []read{
				{kr: namespace, rev: 5, want: []string{"/a", "/a\x00\x00", "/b", "/c"}},
				{kr: namespace, rev: 4, want: []string{"/a", "/b", "/c"}},
				{kr: underA, rev: 5, want: []string{"/a", "/a\x00\x00"}},
				{kr: pastA, rev: 5, want: []string{"/a\x00\x00", "/b"}},
			},
		},
		{
			name: `/a\x00\x00 and /a\x00\x00b together`,
			writes: []oldBinaryWrite{
				{typ: domain.EventTypeCreated, path: "/a\x00\x00", value: "nul"},
				{typ: domain.EventTypeCreated, path: "/a\x00\x00b", value: "nulb"},
			},
			reads: []read{
				{kr: namespace, rev: 6, want: []string{"/a", "/a\x00\x00", "/a\x00\x00b", "/b", "/c"}},
				{kr: namespace, rev: 5, want: []string{"/a", "/a\x00\x00", "/b", "/c"}},
				{kr: namespace, rev: 4, want: []string{"/a", "/b", "/c"}},
				{kr: underA, rev: 6, want: []string{"/a", "/a\x00\x00", "/a\x00\x00b"}},
				{kr: pastA, rev: 6, want: []string{"/a\x00\x00", "/a\x00\x00b", "/b"}},
			},
		},
		{
			name:           `/a\x00\x00b alone with /a rewritten after migration`,
			writes:         []oldBinaryWrite{{typ: domain.EventTypeCreated, path: "/a\x00\x00b", value: "nul"}},
			rewriteA:       true,
			wantRewriteRev: 6,
			reads: []read{
				{kr: namespace, rev: 6, want: []string{"/a", "/a\x00\x00b", "/b", "/c"}},
				{kr: namespace, rev: 5, want: []string{"/a", "/a\x00\x00b", "/b", "/c"}},
				{kr: namespace, rev: 4, want: []string{"/a", "/b", "/c"}},
				{kr: underA, rev: 6, want: []string{"/a", "/a\x00\x00b"}},
				{kr: pastA, rev: 6, want: []string{"/a\x00\x00b", "/b"}},
			},
		},
		{
			name: "both NUL keys with /a rewritten after migration",
			writes: []oldBinaryWrite{
				{typ: domain.EventTypeCreated, path: "/a\x00\x00", value: "nul"},
				{typ: domain.EventTypeCreated, path: "/a\x00\x00b", value: "nulb"},
			},
			rewriteA:       true,
			wantRewriteRev: 7,
			reads: []read{
				{kr: namespace, rev: 7, want: []string{"/a", "/a\x00\x00", "/a\x00\x00b", "/b", "/c"}},
				{kr: namespace, rev: 6, want: []string{"/a", "/a\x00\x00", "/a\x00\x00b", "/b", "/c"}},
				{kr: namespace, rev: 5, want: []string{"/a", "/a\x00\x00", "/b", "/c"}},
				{kr: underA, rev: 7, want: []string{"/a", "/a\x00\x00", "/a\x00\x00b"}},
				{kr: underA, rev: 6, want: []string{"/a", "/a\x00\x00", "/a\x00\x00b"}},
				{kr: pastA, rev: 7, want: []string{"/a\x00\x00", "/a\x00\x00b", "/b"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, mgr := newReconcileRepo(t, false)
			applyOldBinaryWrites(t, mgr, tt.writes)

			_, err := repo.MigrateRevisionRecords(t.Context())
			require.NoError(t, err)

			if tt.rewriteA {
				_, rev, err := repo.PutKey(t.Context(), "ns", "/a", []byte("a-new"), domain.LeaseAssignment{})
				require.NoError(t, err)
				require.Equal(t, tt.wantRewriteRev, rev, "fixture sanity")
			}

			for _, r := range tt.reads {
				// /a was created at revision 1 and rewritten, if at all, at
				// wantRewriteRev.
				wantAMod := int64(1)
				if tt.rewriteA && r.rev >= tt.wantRewriteRev {
					wantAMod = tt.wantRewriteRev
				}

				for _, keysOnly := range []bool{false, true} {
					kvs, _, err := repo.RangeQuery(t.Context(), r.kr.kr, 0, r.rev, keysOnly)
					require.NoError(t, err)

					got := make([]string, 0, len(kvs))
					for _, kv := range kvs {
						got = append(got, kv.Path)

						if kv.Path == "/a" {
							assert.Equal(t, wantAMod, kv.ModRevision,
								"/a mod revision in %s at rev %d", r.kr.name, r.rev)
						}
					}

					assert.Equal(t, r.want, got, "%s at rev %d, keysOnly=%v", r.kr.name, r.rev, keysOnly)
				}
			}
		})
	}
}
