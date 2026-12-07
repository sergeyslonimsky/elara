package config

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
)

func TestRepository_MigrateRevisionRecords_Unrecorded(t *testing.T) {
	t.Parallel()

	repo := newLongKeyPreRecordRepo(t)
	ctx := t.Context()

	got, err := repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)
	assert.Equal(t, RevisionMigration{Seeded: 2, Unrecorded: 1}, got)

	bounds, err := repo.RevisionBounds(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.RevisionBounds{Current: 3, Compacted: 3}, bounds)

	// A second run seeds nothing but still reports the long key.
	got, err = repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)
	assert.Equal(t, RevisionMigration{Unrecorded: 1}, got)

	// A put to the long key is refused: its records would not fit.
	_, _, err = repo.PutKey(ctx, "ns", longKeyPath, []byte("v"), domain.LeaseAssignment{})
	require.ErrorContains(t, err, "namespace and path are 10 bytes too long")

	// Once deleted, it is no longer counted.
	_, _, err = repo.DeleteKeys(ctx, []domain.KeyRef{{Namespace: "ns", Path: longKeyPath}}, false)
	require.NoError(t, err)

	got, err = repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)
	assert.Equal(t, RevisionMigration{}, got)
}

func TestRepository_ReconcileRevisionRecords_LongLegacyKey(t *testing.T) {
	t.Parallel()

	repo, mgr := newReconcileRepo(t, true)
	ctx := t.Context()

	// A rolled-back binary creates a key too long for a record key at rev 5.
	writeLegacyKeys(t, mgr, []legacyKey{{path: longKeyPath, value: "long5", rev: 5}})

	repair, err := repo.ReconcileRevisionRecords(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, repair.LegacyChanges)
	assert.Equal(t, 1, repair.Unrecorded)
	assert.Equal(t, int64(5), repair.Compacted)

	bounds, err := repo.RevisionBounds(ctx)
	require.NoError(t, err)
	require.Equal(t, domain.RevisionBounds{Current: 5, Compacted: 5}, bounds)

	long := &domain.KVPair{
		Namespace: "ns", Path: longKeyPath, Value: []byte("long5"),
		CreateRevision: 5, ModRevision: 5, Version: 1,
	}

	assertRangeAt(t, repo, domaintest.NamespaceKeyRange("ns"), bounds.Current, []*domain.KVPair{
		{Namespace: "ns", Path: "/a", Value: []byte("a1"), CreateRevision: 1, ModRevision: 1, Version: 1},
		{Namespace: "ns", Path: "/b", Value: []byte("b4"), CreateRevision: 2, ModRevision: 4, Version: 2},
		{Namespace: "ns", Path: "/c", Value: []byte("c1"), CreateRevision: 3, ModRevision: 3, Version: 1},
		long,
	})

	// A second run finds nothing to repair.
	again, err := repo.ReconcileRevisionRecords(ctx)
	require.NoError(t, err)
	assert.Equal(t, RevisionRepair{}, again)

	assertRangeAt(t, repo, domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: longKeyPath}),
		bounds.Current, []*domain.KVPair{long})
}

// sliceCursor is an in-memory keyCursor over sorted key/value pairs.
type sliceCursor struct {
	kvs [][2]string
	pos int
}

func newSliceCursor(kvs ...[2]string) *sliceCursor {
	sorted := slices.Clone(kvs)
	slices.SortFunc(sorted, func(x, y [2]string) int { return strings.Compare(x[0], y[0]) })

	return &sliceCursor{kvs: sorted}
}

func (c *sliceCursor) First() ([]byte, []byte) { return c.at(0) }
func (c *sliceCursor) Next() ([]byte, []byte)  { return c.at(c.pos + 1) }

func (c *sliceCursor) Seek(prefix []byte) ([]byte, []byte) {
	i, _ := slices.BinarySearchFunc(c.kvs, prefix, func(kv [2]string, p []byte) int {
		return bytes.Compare([]byte(kv[0]), p)
	})

	return c.at(i)
}

func (c *sliceCursor) at(i int) ([]byte, []byte) {
	c.pos = i
	if i < 0 || i >= len(c.kvs) {
		return nil, nil
	}

	return []byte(c.kvs[i][0]), []byte(c.kvs[i][1])
}

func TestMergedKeyCursor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a, b [][2]string
		// seek starts the walk with Seek instead of First when set.
		seek string
		want []string
	}{
		{
			name: "interleaved keys come out in order",
			a:    [][2]string{{"k1", "a"}, {"k3", "a"}, {"k5", "a"}},
			b:    [][2]string{{"k2", "b"}, {"k4", "b"}},
			want: []string{"k1=a", "k2=b", "k3=a", "k4=b", "k5=a"},
		},
		{
			name: "shared key is returned once with a's value",
			a:    [][2]string{{"k1", "a"}, {"k2", "a"}},
			b:    [][2]string{{"k2", "b"}, {"k3", "b"}},
			want: []string{"k1=a", "k2=a", "k3=b"},
		},
		{
			name: "a empty",
			b:    [][2]string{{"k1", "b"}, {"k2", "b"}},
			want: []string{"k1=b", "k2=b"},
		},
		{
			name: "b empty",
			a:    [][2]string{{"k1", "a"}, {"k2", "a"}},
			want: []string{"k1=a", "k2=a"},
		},
		{
			name: "both empty",
		},
		{
			name: "seek lands on both cursors",
			a:    [][2]string{{"k1", "a"}, {"k3", "a"}, {"k5", "a"}},
			b:    [][2]string{{"k2", "b"}, {"k3", "b"}, {"k4", "b"}},
			seek: "k3",
			want: []string{"k3=a", "k4=b", "k5=a"},
		},
		{
			name: "seek between keys",
			a:    [][2]string{{"k1", "a"}, {"k5", "a"}},
			b:    [][2]string{{"k2", "b"}, {"k4", "b"}},
			seek: "k3",
			want: []string{"k4=b", "k5=a"},
		},
		{
			name: "seek past every key",
			a:    [][2]string{{"k1", "a"}},
			b:    [][2]string{{"k2", "b"}},
			seek: "k9",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := &mergedKeyCursor{a: newSliceCursor(tt.a...), b: newSliceCursor(tt.b...)}

			var k, v []byte
			if tt.seek != "" {
				k, v = m.Seek([]byte(tt.seek))
			} else {
				k, v = m.First()
			}

			var got []string
			for ; k != nil; k, v = m.Next() {
				got = append(got, string(k)+"="+string(v))
			}

			assert.Equal(t, tt.want, got)

			k, _ = m.Next()
			assert.Nil(t, k, "an exhausted cursor stays exhausted")
		})
	}
}
