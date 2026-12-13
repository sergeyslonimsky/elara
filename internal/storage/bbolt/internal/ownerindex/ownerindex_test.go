package ownerindex_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/ownerindex"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const (
	bucketIndex  = "idx"
	bucketThings = "things"
	bucketNotes  = "notes"
)

type thing struct {
	Name string `json:"name"`
}

type note struct {
	Text string `json:"text"`
}

func TestKey(t *testing.T) {
	t.Parallel()

	// The layout is persisted: indexes already on disk must keep resolving.
	assert.Equal(t, []byte("user-1\x00pat-1"), ownerindex.Key("user-1", "pat-1"))
}

func TestIndex_Children(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		owner string
		inTx  bool
		want  []string
	}{
		{name: "children in key order outside a tx", owner: "u", want: []string{"a", "b"}},
		{name: "children in key order inside a tx", owner: "u", inTx: true, want: []string{"a", "b"}},
		{name: "an owner whose ID extends another's is kept apart", owner: "u1", want: []string{"x"}},
		{name: "owner without children", owner: "nobody"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, map[string]map[string]string{
				// "u\x00" alone is a key with an empty child and is never returned.
				bucketIndex: {"u\x00b": "", "u\x00a": "", "u1\x00x": "", "u\x00": ""},
			})
			idx := ownerindex.Index{Bucket: bucketIndex}

			children := func(ctx context.Context) ([]string, error) {
				return idx.Children(dbm.GetQuerier(ctx), tt.owner)
			}

			var (
				got []string
				err error
			)
			if tt.inTx {
				got, err = storage.InReadTx(t.Context(), dbm, children)
			} else {
				got, err = children(t.Context())
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestIndex_Add(t *testing.T) {
	t.Parallel()

	dbm := newManager(t, map[string]map[string]string{bucketIndex: {}})
	idx := ownerindex.Index{Bucket: bucketIndex}

	err := dbm.WithTx(t.Context(), func(ctx context.Context) error {
		q := dbm.GetQuerier(ctx)
		if err := idx.Add(q, "u", "b"); err != nil {
			return err
		}

		return idx.Add(q, "u", "a")
	})
	require.NoError(t, err)

	got, err := idx.Children(dbm.GetQuerier(t.Context()), "u")
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, got)

	assert.Equal(t, []byte{}, dbm.GetQuerier(t.Context()).Bucket(bucketIndex).Get(ownerindex.Key("u", "a")),
		"an index entry carries an empty value")
}

func TestIndex_Remove(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		owner string
		child string
		want  map[string][]string
	}{
		{
			name:  "removes one child and keeps its siblings and other owners",
			owner: "u",
			child: "b",
			want:  map[string][]string{"u": {"a", "c"}, "v": {"b"}},
		},
		{
			name:  "an absent entry is not an error",
			owner: "u",
			child: "missing",
			want:  map[string][]string{"u": {"a", "b", "c"}, "v": {"b"}},
		},
		{
			name:  "an absent owner is not an error",
			owner: "nobody",
			child: "a",
			want:  map[string][]string{"u": {"a", "b", "c"}, "v": {"b"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, map[string]map[string]string{
				bucketIndex: {"u\x00a": "", "u\x00b": "", "u\x00c": "", "v\x00b": ""},
			})
			idx := ownerindex.Index{Bucket: bucketIndex}

			err := dbm.WithTx(t.Context(), func(ctx context.Context) error {
				return idx.Remove(dbm.GetQuerier(ctx), tt.owner, tt.child)
			})
			require.NoError(t, err)

			for owner, want := range tt.want {
				got, err := idx.Children(dbm.GetQuerier(t.Context()), owner)
				require.NoError(t, err)
				assert.Equal(t, want, got, "children of %s", owner)
			}
		})
	}
}

func TestIndex_Load(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		index   map[string]string
		wantErr string
		want    []thing
	}{
		{
			name:  "loads children in key order",
			index: map[string]string{"u\x00t2": "", "u\x00t1": ""},
			want:  []thing{{Name: "one"}, {Name: "two"}},
		},
		{
			name:  "skips an orphaned entry",
			index: map[string]string{"u\x00t1": "", "u\x00gone": ""},
			want:  []thing{{Name: "one"}},
		},
		{
			name:  "owner without children gives an empty list",
			index: map[string]string{"v\x00t1": ""},
			want:  []thing{},
		},
		{
			name:    "an undecodable record names its ID",
			index:   map[string]string{"u\x00bad": ""},
			wantErr: "get bad:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, map[string]map[string]string{
				bucketIndex:  tt.index,
				bucketThings: {"t1": `{"name":"one"}`, "t2": `{"name":"two"}`, "bad": "not-json"},
			})
			idx := ownerindex.Index{Bucket: bucketIndex}

			got, err := idx.Load[thing](dbm.GetQuerier(t.Context()), "u", bucketThings)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestIndex_Load_RecordTypePerCall checks that one Index value loads records
// of different types: the type parameter belongs to the call, not the index.
func TestIndex_Load_RecordTypePerCall(t *testing.T) {
	t.Parallel()

	dbm := newManager(t, map[string]map[string]string{
		bucketIndex:  {"u\x00k1": ""},
		bucketThings: {"k1": `{"name":"a thing"}`},
		bucketNotes:  {"k1": `{"text":"a note"}`},
	})
	idx := ownerindex.Index{Bucket: bucketIndex}
	q := dbm.GetQuerier(t.Context())

	things, err := idx.Load[thing](q, "u", bucketThings)
	require.NoError(t, err)
	assert.Equal(t, []thing{{Name: "a thing"}}, things)

	notes, err := idx.Load[note](q, "u", bucketNotes)
	require.NoError(t, err)
	assert.Equal(t, []note{{Text: "a note"}}, notes)
}

// newManager opens a temp bbolt file with the given buckets, seeded with raw
// values so malformed records and bare index keys can be stored.
func newManager(t *testing.T, buckets map[string]map[string]string) bbolt.Manager {
	t.Helper()

	db, err := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	err = db.Update(func(tx *bolt.Tx) error {
		for name, seed := range buckets {
			b, err := tx.CreateBucketIfNotExists([]byte(name))
			if err != nil {
				return err
			}

			for k, v := range seed {
				if err := b.Put([]byte(k), []byte(v)); err != nil {
					return err
				}
			}
		}

		return nil
	})
	require.NoError(t, err)

	return bbolt.NewManager(db)
}
