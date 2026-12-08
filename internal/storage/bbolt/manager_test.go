package bbolt_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	"github.com/sergeyslonimsky/elara/internal/storage/storagetest"
)

func TestManager_Contract(t *testing.T) {
	t.Parallel()

	storagetest.RunManagerContract(t, func(t *testing.T) storage.Manager {
		t.Helper()
		path := filepath.Join(t.TempDir(), "test.db")
		db, err := bolt.Open(path, 0o600, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = db.Close()
		})

		return bbolt.NewManager(db)
	})
}

func TestManager_Stats(t *testing.T) {
	t.Parallel()

	bucket := []byte("data")
	value := bytes.Repeat([]byte("x"), 1<<10)

	tests := []struct {
		name     string
		setup    func(t *testing.T, db *bolt.DB)
		wantFree bool
	}{
		{
			name:     "fresh database has no free space",
			setup:    func(_ *testing.T, _ *bolt.DB) {},
			wantFree: false,
		},
		{
			name: "deleted data is counted as free, not in use",
			setup: func(t *testing.T, db *bolt.DB) {
				t.Helper()

				require.NoError(t, db.Update(func(tx *bolt.Tx) error {
					b, err := tx.CreateBucket(bucket)
					if err != nil {
						return err
					}

					for i := range 256 {
						if err := b.Put([]byte{byte(i)}, value); err != nil {
							return err
						}
					}

					return nil
				}))
				require.NoError(t, db.Update(func(tx *bolt.Tx) error {
					return tx.DeleteBucket(bucket)
				}))
				// Pages a transaction frees stay pending until a later write
				// transaction releases them to the freelist.
				require.NoError(t, db.Update(func(_ *bolt.Tx) error { return nil }))
			},
			wantFree: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "test.db")
			db, err := bolt.Open(path, 0o600, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })

			tt.setup(t, db)

			got, err := bbolt.NewManager(db).Stats(t.Context())
			require.NoError(t, err)

			info, err := os.Stat(path)
			require.NoError(t, err)

			assert.Positive(t, got.Size)
			assert.LessOrEqual(t, got.Size, info.Size())
			assert.Positive(t, got.SizeInUse)
			assert.Equal(t, tt.wantFree, got.SizeInUse < got.Size)
		})
	}
}
