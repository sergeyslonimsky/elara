package config

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
)

// countingCursor is an in-memory bbolt.Cursor over sorted keys that counts the
// keys it hands out, so a test can tell a bounded walk from a scan.
type countingCursor struct {
	keys  [][]byte
	pos   int
	reads int
}

func newCountingCursor(keys ...[]byte) *countingCursor {
	sorted := slices.Clone(keys)
	slices.SortFunc(sorted, bytes.Compare)

	return &countingCursor{keys: sorted}
}

func (c *countingCursor) First() ([]byte, []byte) { return c.at(0) }
func (c *countingCursor) Last() ([]byte, []byte)  { return c.at(len(c.keys) - 1) }
func (c *countingCursor) Next() ([]byte, []byte)  { return c.at(c.pos + 1) }
func (c *countingCursor) Prev() ([]byte, []byte)  { return c.at(c.pos - 1) }

func (c *countingCursor) Seek(prefix []byte) ([]byte, []byte) {
	i, _ := slices.BinarySearchFunc(c.keys, prefix, bytes.Compare)

	return c.at(i)
}

func (c *countingCursor) at(i int) ([]byte, []byte) {
	c.pos = i
	if i < 0 || i >= len(c.keys) {
		return nil, nil
	}

	c.reads++

	return c.keys[i], []byte{}
}

// bigNamespace is 1000 keys of ns plus its siblings.
func bigNamespace() *countingCursor {
	keys := make([][]byte, 0, 1003)

	for i := range 1000 {
		keys = append(keys, configKey("ns", fmt.Sprintf("/k%04d", i)))
	}

	for _, ns := range []string{"ns-x", "ns0", "a"} {
		keys = append(keys, configKey(ns, "/k"))
	}

	return newCountingCursor(keys...)
}

func walkedPaths(t *testing.T, c *countingCursor, kr domain.KeyRange) []string {
	t.Helper()

	var got []string

	err := walkRange(c, kr, func(_, _ []byte, ref domain.KeyRef) (bool, error) {
		got = append(got, string(domain.EncodeKey(ref)))

		return false, nil
	})
	require.NoError(t, err)

	return got
}

func TestWalkRange_StopsPastTheEnd(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		keys domain.KeyRange
		want []string
		// maxReads bounds the keys the cursor may hand out; a walk that scans
		// the rest of the 1000-key namespace blows it.
		maxReads int
	}{
		{
			name:     "confined range with no match",
			keys:     domaintest.KeyRange([]byte("/ns/a"), []byte("/ns/b")),
			maxReads: 2,
		},
		{
			name:     "confined range matching two keys mid-namespace",
			keys:     domaintest.KeyRange([]byte("/ns/k0500"), []byte("/ns/k0502")),
			want:     []string{"/ns/k0500", "/ns/k0501"},
			maxReads: 4,
		},
		{
			name: "unbounded range starting mid-namespace seeks to its start",
			keys: domaintest.KeyRange([]byte("/ns/k0998"), nil),
			want: []string{"/ns/k0998", "/ns/k0999", "/ns0/k"},
			// The namespace listing reads one key per namespace.
			maxReads: 4 + 4,
		},
		{
			name:     "multi-namespace range ending early stops at its end",
			keys:     domaintest.KeyRange([]byte("/ns"), []byte("/ns/k0001")),
			want:     []string{"/ns-x/k", "/ns/k0000"},
			maxReads: 4 + 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := bigNamespace()

			assert.Equal(t, tt.want, walkedPaths(t, c, tt.keys))
			assert.LessOrEqual(t, c.reads, tt.maxReads, "cursor reads")
		})
	}
}

func TestNamespacesInEtcdOrder_RejectsKeyWithoutNamespace(t *testing.T) {
	t.Parallel()

	c := newCountingCursor([]byte("orphan"), configKey("ns", "/k"))

	_, err := namespacesInEtcdOrder(c)
	require.ErrorIs(t, err, errCorruptMetaKey)
}

// TestRepository_RangeQuery_AtRevisionAroundNUL is the regression for the
// record-key cursor around NUL: a key's records are filed under key + NUL +
// revision, so the raw seek for "/a\x00" lands on /a's records (Seek must step
// past /a), and the records of a legacy "/a\x00b" sit right after /a's (Next
// must not skip them).
func TestRepository_RangeQuery_AtRevisionAroundNUL(t *testing.T) {
	t.Parallel()

	nsRef := func(path string) domain.KeyRef { return domain.KeyRef{Namespace: "ns", Path: path} }

	tests := []struct {
		name string
		// legacyNUL seeds "/a\x00b" at revision 5, as a binary from before NUL
		// was refused wrote it, and migrates it to records.
		legacyNUL bool
		kr        domain.KeyRange
		rev       int64
		want      []string
	}{
		{
			name: "range from /a NUL starts past /a",
			kr:   domaintest.KeyRangeBetween(nsRef("/a\x00"), nsRef("/c")),
			rev:  4,
			want: []string{"/b"},
		},
		{
			name:      "legacy NUL key is listed after the key it extends",
			legacyNUL: true,
			kr:        domaintest.NamespaceKeyRange("ns"),
			rev:       5,
			want:      []string{"/a", "/a\x00b", "/b", "/c"},
		},
		{
			name:      "range from /a NUL starts at the legacy NUL key",
			legacyNUL: true,
			kr:        domaintest.KeyRangeBetween(nsRef("/a\x00"), nsRef("/c")),
			rev:       5,
			want:      []string{"/a\x00b", "/b"},
		},
		{
			name:      "legacy NUL key before its creation is absent",
			legacyNUL: true,
			kr:        domaintest.NamespaceKeyRange("ns"),
			rev:       4,
			want:      []string{"/a", "/b", "/c"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, mgr := newReconcileRepo(t, false)

			if tt.legacyNUL {
				applyOldBinaryWrites(t, mgr, []oldBinaryWrite{
					{typ: domain.EventTypeCreated, path: "/a\x00b", value: "nul"},
				})

				_, err := repo.MigrateRevisionRecords(t.Context())
				require.NoError(t, err)
			}

			for _, keysOnly := range []bool{false, true} {
				assert.Equal(t, tt.want, rangePathsAt(t, repo, tt.kr, tt.rev, keysOnly), "keysOnly=%v", keysOnly)
			}
		})
	}
}

// rangePathsAt returns the paths a range read at rev lists, in order; a
// keys-only read must carry no value.
func rangePathsAt(t *testing.T, repo *Repository, kr domain.KeyRange, rev int64, keysOnly bool) []string {
	t.Helper()

	kvs, _, err := repo.RangeQuery(t.Context(), kr, 0, rev, keysOnly)
	require.NoError(t, err)

	paths := make([]string, 0, len(kvs))
	for _, kv := range kvs {
		paths = append(paths, kv.Path)

		if keysOnly {
			assert.Nil(t, kv.Value, "keys-only read of %q carries no value", kv.Path)
		}
	}

	return paths
}
