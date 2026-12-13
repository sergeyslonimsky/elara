package sweep_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/sweep"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const bucketItems = "items"

type item struct {
	N int `json:"n"`
}

func TestStep(t *testing.T) {
	t.Parallel()

	seed := map[string]string{
		"a": `{"n":1}`,
		"b": `{"n":2}`,
		"c": `{"n":3}`,
		"d": `{"n":4}`,
	}
	even := func(i item) bool { return i.N%2 == 0 }

	tests := []struct {
		name     string
		seed     map[string]string
		after    string
		limit    int
		want     []item
		wantNext string
		wantErr  string
	}{
		{
			name:     "from the first key, stops at the limit",
			seed:     seed,
			limit:    2,
			want:     []item{{N: 2}},
			wantNext: "b",
		},
		{
			name:     "resumes strictly after the given key",
			seed:     seed,
			after:    "b",
			limit:    1,
			wantNext: "c",
		},
		{
			name:     "reaching the end returns an empty next key",
			seed:     seed,
			after:    "b",
			limit:    2,
			want:     []item{{N: 4}},
			wantNext: "",
		},
		{
			name:     "a limit covering the whole bucket ends the walk",
			seed:     seed,
			limit:    10,
			want:     []item{{N: 2}, {N: 4}},
			wantNext: "",
		},
		{
			name:     "a limit exactly the row count ends the walk",
			seed:     seed,
			limit:    4,
			want:     []item{{N: 2}, {N: 4}},
			wantNext: "",
		},
		{
			name:     "resumes after a key that no longer exists",
			seed:     map[string]string{"a": `{"n":1}`, "c": `{"n":4}`, "d": `{"n":6}`},
			after:    "b",
			limit:    1,
			want:     []item{{N: 4}},
			wantNext: "c",
		},
		{
			name:     "after the last key there is nothing left",
			seed:     seed,
			after:    "d",
			limit:    5,
			wantNext: "",
		},
		{
			name:     "a limit below one ends the walk at once",
			seed:     seed,
			limit:    0,
			wantNext: "",
		},
		{
			name:     "an empty bucket",
			seed:     map[string]string{},
			limit:    3,
			wantNext: "",
		},
		{
			name:    "an undecodable record names its key",
			seed:    map[string]string{"a": `{"n":1}`, "b": "not-json"},
			limit:   5,
			wantErr: `decode items "b":`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbm := newManager(t, tt.seed)

			var (
				got  []item
				next string
			)

			err := dbm.WithTx(t.Context(), func(ctx context.Context) error {
				var err error

				got, next, err = sweep.Step(dbm.GetQuerier(ctx), bucketItems, tt.after, tt.limit, even)

				return err
			})

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantNext, next)
		})
	}
}

// newManager opens a temp bbolt file with the items bucket seeded with raw
// values, so malformed records can be stored.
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
