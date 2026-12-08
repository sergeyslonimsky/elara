package bbolt_test

import (
	"bytes"
	"context"
	"errors"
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

func TestManager_Snapshot(t *testing.T) {
	t.Parallel()

	bucket := []byte("data")
	key := []byte("written-before")
	value := []byte("committed value")
	errBoom := errors.New("boom")

	tests := []struct {
		name string
		// call takes the snapshot through m, either directly or from inside a
		// transaction, passing fn on.
		call    func(ctx context.Context, m *bbolt.Manager, fn func(storage.Snapshot) error) error
		fnErr   error
		errIs   error
		wantErr string
	}{
		{
			name: "copies the committed database",
			call: func(ctx context.Context, m *bbolt.Manager, fn func(storage.Snapshot) error) error {
				return m.Snapshot(ctx, fn)
			},
		},
		{
			name: "refused inside a transaction",
			call: func(ctx context.Context, m *bbolt.Manager, fn func(storage.Snapshot) error) error {
				return m.WithTx(ctx, func(ctx context.Context) error {
					return m.Snapshot(ctx, fn)
				})
			},
			errIs: storage.ErrSnapshotInTransaction,
		},
		{
			name: "error from fn propagates",
			call: func(ctx context.Context, m *bbolt.Manager, fn func(storage.Snapshot) error) error {
				return m.Snapshot(ctx, fn)
			},
			fnErr:   errBoom,
			wantErr: "bbolt: snapshot: boom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, err := bolt.Open(filepath.Join(t.TempDir(), "test.db"), 0o600, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })

			require.NoError(t, db.Update(func(tx *bolt.Tx) error {
				b, err := tx.CreateBucket(bucket)
				if err != nil {
					return err
				}

				return b.Put(key, value)
			}))

			var (
				copied  bytes.Buffer
				size    int64
				written int64
			)

			err = tt.call(t.Context(), bbolt.NewManager(db), func(snap storage.Snapshot) error {
				if tt.fnErr != nil {
					return tt.fnErr
				}

				size = snap.Size()

				var err error
				written, err = snap.WriteTo(&copied)

				return err
			})

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Zero(t, copied.Len(), "nothing is copied")

				return
			}
			if tt.wantErr != "" {
				require.ErrorIs(t, err, tt.fnErr)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)

			assert.Positive(t, size)
			assert.Equal(t, size, written, "WriteTo writes exactly Size bytes")
			assert.Equal(t, size, int64(copied.Len()))

			assert.Equal(t, value, readCopiedKey(t, copied.Bytes(), bucket, key))
		})
	}
}

// readCopiedKey writes a snapshot to a file, opens it as a bbolt database and
// returns the value under bucket/key.
func readCopiedKey(t *testing.T, snapshot, bucket, key []byte) []byte {
	t.Helper()

	path := filepath.Join(t.TempDir(), "copy.db")
	require.NoError(t, os.WriteFile(path, snapshot, 0o600))

	db, err := bolt.Open(path, 0o600, &bolt.Options{ReadOnly: true})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	var got []byte

	require.NoError(t, db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		require.NotNil(t, b, "the copy holds the bucket")

		got = bytes.Clone(b.Get(key))

		return nil
	}))

	return got
}
