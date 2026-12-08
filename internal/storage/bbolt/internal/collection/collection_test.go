package collection_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/collection"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const bucketItems = "items"

type itemMeta struct {
	Value int `json:"value"`
}

type item struct {
	ID    string
	Value int
}

func TestCollection_Get(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		seed    map[string]string
		ops     collection.Ops
		label   func(key []byte) string
		key     string
		errIs   error
		wantErr string
		want    *item
	}{
		{
			name: "returns the record with its key",
			seed: map[string]string{"a": `{"value":1}`},
			key:  "a",
			want: &item{ID: "a", Value: 1},
		},
		{
			name:    "missing key is ErrResourceNotFound named by kind and key",
			key:     "missing",
			errIs:   storage.ErrResourceNotFound,
			wantErr: "item missing: resource not found",
		},
		{
			name:    "label renders the key in the not-found message",
			label:   strings.ToUpper,
			key:     "missing",
			errIs:   storage.ErrResourceNotFound,
			wantErr: "item MISSING: resource not found",
		},
		{
			name:    "decode error wrapped with the default prefix",
			seed:    map[string]string{"bad": "not-json"},
			key:     "bad",
			wantErr: `get item: decode "bad":`,
		},
		{
			name:    "decode error wrapped with the Ops prefix",
			seed:    map[string]string{"bad": "not-json"},
			ops:     collection.Ops{Get: "get"},
			key:     "bad",
			wantErr: `get: decode "bad":`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, tt.seed)
			c := newCollection(dbm)
			c.Ops = tt.ops
			if tt.label != nil {
				c.Label = func(key []byte) string { return tt.label(string(key)) }
			}

			got, err := c.Get(t.Context(), []byte(tt.key))

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, got)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCollection_Create(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		bucket  string
		seed    map[string]string
		ops     collection.Ops
		in      *item
		errIs   error
		wantErr string
		want    []*item
	}{
		{
			name:   "stores a new record",
			bucket: bucketItems,
			in:     &item{ID: "a", Value: 1},
			want:   []*item{{ID: "a", Value: 1}},
		},
		{
			name:    "taken key is ErrResourceAlreadyExists and keeps the old record",
			bucket:  bucketItems,
			seed:    map[string]string{"a": `{"value":1}`},
			in:      &item{ID: "a", Value: 2},
			errIs:   storage.ErrResourceAlreadyExists,
			wantErr: "item a exists: resource already exists",
			want:    []*item{{ID: "a", Value: 1}},
		},
		{
			name:    "write error wrapped with the default prefix",
			bucket:  "absent",
			in:      &item{ID: "a", Value: 1},
			errIs:   bbolt.ErrBucketNotFound,
			wantErr: "create item:",
		},
		{
			name:    "write error wrapped with the Ops prefix",
			bucket:  "absent",
			ops:     collection.Ops{Create: "put"},
			in:      &item{ID: "a", Value: 1},
			errIs:   bbolt.ErrBucketNotFound,
			wantErr: "put:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, tt.seed)
			c := newCollection(dbm)
			c.Bucket = tt.bucket
			c.Ops = tt.ops

			err := c.Create(t.Context(), []byte(tt.in.ID), tt.in)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			if tt.want != nil {
				assert.Equal(t, tt.want, listAll(t, dbm))
			}
		})
	}
}

func TestCollection_Update(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		bucket  string
		seed    map[string]string
		ops     collection.Ops
		in      *item
		errIs   error
		wantErr string
		want    []*item
	}{
		{
			name:   "overwrites an existing record",
			bucket: bucketItems,
			seed:   map[string]string{"a": `{"value":1}`},
			in:     &item{ID: "a", Value: 2},
			want:   []*item{{ID: "a", Value: 2}},
		},
		{
			name:    "missing key is ErrResourceNotFound and writes nothing",
			bucket:  bucketItems,
			seed:    map[string]string{"b": `{"value":1}`},
			in:      &item{ID: "a", Value: 2},
			errIs:   storage.ErrResourceNotFound,
			wantErr: "item a: resource not found",
			want:    []*item{{ID: "b", Value: 1}},
		},
		{
			name:    "missing bucket is ErrResourceNotFound",
			bucket:  "absent",
			ops:     collection.Ops{Update: "put"},
			in:      &item{ID: "a", Value: 1},
			errIs:   storage.ErrResourceNotFound,
			wantErr: "item a: resource not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, tt.seed)
			c := newCollection(dbm)
			c.Bucket = tt.bucket
			c.Ops = tt.ops

			err := c.Update(t.Context(), []byte(tt.in.ID), tt.in)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			if tt.want != nil {
				assert.Equal(t, tt.want, listAll(t, dbm))
			}
		})
	}
}

func TestCollection_Delete(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		seed    map[string]string
		key     string
		errIs   error
		wantErr string
		want    []*item
	}{
		{
			name: "removes an existing record",
			seed: map[string]string{"a": `{"value":1}`, "b": `{"value":2}`},
			key:  "a",
			want: []*item{{ID: "b", Value: 2}},
		},
		{
			name:    "missing key is ErrResourceNotFound",
			seed:    map[string]string{"b": `{"value":2}`},
			key:     "a",
			errIs:   storage.ErrResourceNotFound,
			wantErr: "item a: resource not found",
			want:    []*item{{ID: "b", Value: 2}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, tt.seed)
			c := newCollection(dbm)

			err := c.Delete(t.Context(), []byte(tt.key))

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tt.want, listAll(t, dbm))
		})
	}
}

func TestCollection_List(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		bucket  string
		seed    map[string]string
		ops     collection.Ops
		errIs   error
		wantErr string
		want    []*item
	}{
		{
			name:   "returns every record in key order",
			bucket: bucketItems,
			seed:   map[string]string{"b": `{"value":2}`, "a": `{"value":1}`},
			want:   []*item{{ID: "a", Value: 1}, {ID: "b", Value: 2}},
		},
		{
			name:   "empty bucket",
			bucket: bucketItems,
			want:   nil,
		},
		{
			name:    "decode error wrapped with the default prefix",
			bucket:  bucketItems,
			seed:    map[string]string{"a": "not-json"},
			wantErr: `list item: bbolt foreach: decode "a":`,
		},
		{
			name:    "missing bucket wrapped with the Ops prefix",
			bucket:  "absent",
			ops:     collection.Ops{List: "list"},
			errIs:   bbolt.ErrBucketNotFound,
			wantErr: "list:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, tt.seed)
			c := newCollection(dbm)
			c.Bucket = tt.bucket
			c.Ops = tt.ops

			got, err := c.List(t.Context())

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCollection_JoinsCallerTx(t *testing.T) {
	t.Parallel()

	errRollback := errors.New("rollback")

	tests := []struct {
		name string
		run  func(ctx context.Context, c collection.Collection[itemMeta, *item]) error
	}{
		{
			name: "create",
			run: func(ctx context.Context, c collection.Collection[itemMeta, *item]) error {
				return c.Create(ctx, []byte("new"), &item{ID: "new", Value: 1})
			},
		},
		{
			name: "update",
			run: func(ctx context.Context, c collection.Collection[itemMeta, *item]) error {
				return c.Update(ctx, []byte("a"), &item{ID: "a", Value: 9})
			},
		},
		{
			name: "delete",
			run: func(ctx context.Context, c collection.Collection[itemMeta, *item]) error {
				return c.Delete(ctx, []byte("a"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, map[string]string{"a": `{"value":1}`})
			c := newCollection(dbm)

			err := dbm.WithTx(t.Context(), func(ctx context.Context) error {
				if err := tt.run(ctx, c); err != nil {
					return err
				}

				return errRollback
			})
			require.ErrorIs(t, err, errRollback)

			assert.Equal(t, []*item{{ID: "a", Value: 1}}, listAll(t, dbm), "the caller's rollback undoes the write")
		})
	}
}

func newCollection(dbm bbolt.Manager) collection.Collection[itemMeta, *item] {
	return collection.Collection[itemMeta, *item]{
		DBM:    dbm,
		Bucket: bucketItems,
		Kind:   "item",
		ToDomain: func(key []byte, m itemMeta) *item {
			return &item{ID: string(key), Value: m.Value}
		},
		ToMeta: func(d *item) itemMeta {
			return itemMeta{Value: d.Value}
		},
	}
}

// newManager opens a temp bbolt file with the items bucket, seeded with raw
// values so malformed records can be stored.
func newManager(t *testing.T, seed map[string]string) bbolt.Manager {
	t.Helper()

	db, err := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	err = db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte(bucketItems))
		if err != nil {
			return err
		}

		for k, v := range seed {
			if err := b.Put([]byte(k), []byte(v)); err != nil {
				return err
			}
		}

		return nil
	})
	require.NoError(t, err)

	return bbolt.NewManager(db)
}

func listAll(t *testing.T, dbm bbolt.Manager) []*item {
	t.Helper()

	got, err := newCollection(dbm).List(t.Context())
	require.NoError(t, err)

	return got
}
