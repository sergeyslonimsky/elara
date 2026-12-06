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
