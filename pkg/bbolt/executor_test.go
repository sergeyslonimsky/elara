package bbolt_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestGet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		setup   func(t *testing.T, db *bolt.DB)
		key     string
		errIs   error
		wantErr string
		want    testItem
	}{
		{
			name: "success",
			setup: func(t *testing.T, db *bolt.DB) {
				t.Helper()
				putRaw(t, db, "items", "a", `{"id":"a","value":1}`)
			},
			key:  "a",
			want: testItem{ID: "a", Value: 1},
		},
		{
			name:  "not found",
			setup: func(*testing.T, *bolt.DB) {},
			key:   "missing",
			errIs: bbolt.ErrNotFound,
		},
		{
			name: "decode error",
			setup: func(t *testing.T, db *bolt.DB) {
				t.Helper()
				putRaw(t, db, "items", "bad", "not-json")
			},
			key:     "bad",
			wantErr: `decode "bad": json unmarshal:`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDB(t, "items")
			tt.setup(t, db)
			mgr := bbolt.NewManager(db)

			got, err := bbolt.Get[testItem](mgr.GetQuerier(t.Context()), "items", []byte(tt.key))

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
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

func TestGetWithCodec_CustomCodecDecodeError(t *testing.T) {
	t.Parallel()

	db := newTestDB(t, "items")
	putRaw(t, db, "items", "a", "1")
	mgr := bbolt.NewManager(db)

	_, err := bbolt.GetWithCodec[testItem](mgr.GetQuerier(t.Context()), "items", []byte("a"), failCodec[testItem]{})
	require.ErrorContains(t, err, `decode "a": unmarshal fail`)
}

func TestPut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		bucketExists bool
		key          string
		value        testItem
		codec        bbolt.Codec[testItem]
		errIs        error
		wantErr      string
	}{
		{
			name:         "success",
			bucketExists: true,
			key:          "a",
			value:        testItem{ID: "a", Value: 1},
			codec:        bbolt.JSONCodec[testItem]{},
		},
		{
			name:         "bucket missing",
			bucketExists: false,
			key:          "a",
			value:        testItem{ID: "a"},
			codec:        bbolt.JSONCodec[testItem]{},
			errIs:        bbolt.ErrBucketNotFound,
		},
		{
			name:         "encode error",
			bucketExists: true,
			key:          "a",
			value:        testItem{ID: "a"},
			codec:        failCodec[testItem]{},
			wantErr:      `encode "a": marshal fail`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var db *bolt.DB
			if tt.bucketExists {
				db = newTestDB(t, "items")
			} else {
				db = newTestDB(t)
			}
			mgr := bbolt.NewManager(db)

			err := bbolt.PutWithCodec(mgr.GetQuerier(t.Context()), "items", []byte(tt.key), tt.value, tt.codec)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)

			got, getErr := bbolt.Get[testItem](mgr.GetQuerier(t.Context()), "items", []byte(tt.key))
			require.NoError(t, getErr)
			assert.Equal(t, tt.value, got)
		})
	}
}

func TestDelete(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		bucketExists bool
		seed         bool
		key          string
		errIs        error
	}{
		{name: "success", bucketExists: true, seed: true, key: "a"},
		{name: "missing key is noop", bucketExists: true, seed: false, key: "missing"},
		{name: "bucket missing", bucketExists: false, key: "a", errIs: bbolt.ErrBucketNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var db *bolt.DB
			if tt.bucketExists {
				db = newTestDB(t, "items")
			} else {
				db = newTestDB(t)
			}
			mgr := bbolt.NewManager(db)

			if tt.seed {
				require.NoError(
					t,
					bbolt.Put(mgr.GetQuerier(t.Context()), "items", []byte(tt.key), testItem{ID: tt.key}),
				)
			}

			err := bbolt.Delete(mgr.GetQuerier(t.Context()), "items", []byte(tt.key))

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			require.NoError(t, err)
			assert.False(t, bbolt.Exists(mgr.GetQuerier(t.Context()), "items", []byte(tt.key)))
		})
	}
}

func TestExists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		seed bool
		key  string
		want bool
	}{
		{name: "present", seed: true, key: "a", want: true},
		{name: "absent", seed: false, key: "missing", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDB(t, "items")
			mgr := bbolt.NewManager(db)

			if tt.seed {
				require.NoError(
					t,
					bbolt.Put(mgr.GetQuerier(t.Context()), "items", []byte(tt.key), testItem{ID: tt.key}),
				)
			}

			assert.Equal(t, tt.want, bbolt.Exists(mgr.GetQuerier(t.Context()), "items", []byte(tt.key)))
		})
	}
}

func TestList(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		setup   func(t *testing.T, db *bolt.DB)
		wantErr string
		want    []testItem
	}{
		{
			name: "success in key order",
			setup: func(t *testing.T, db *bolt.DB) {
				t.Helper()
				putRaw(t, db, "items", "a", `{"id":"a","value":1}`)
				putRaw(t, db, "items", "b", `{"id":"b","value":2}`)
			},
			want: []testItem{{ID: "a", Value: 1}, {ID: "b", Value: 2}},
		},
		{
			name:  "empty bucket",
			setup: func(*testing.T, *bolt.DB) {},
			want:  nil,
		},
		{
			name: "decode error aborts",
			setup: func(t *testing.T, db *bolt.DB) {
				t.Helper()
				putRaw(t, db, "items", "a", `{"id":"a","value":1}`)
				putRaw(t, db, "items", "b", "not-json")
			},
			wantErr: `list bucket "items": bbolt foreach: decode "b":`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDB(t, "items")
			tt.setup(t, db)
			mgr := bbolt.NewManager(db)

			got, err := bbolt.List[testItem](mgr.GetQuerier(t.Context()), "items")

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestList_BucketMissing(t *testing.T) {
	t.Parallel()

	db := newTestDB(t) // no buckets
	mgr := bbolt.NewManager(db)

	_, err := bbolt.List[testItem](mgr.GetQuerier(t.Context()), "items")
	require.ErrorIs(t, err, bbolt.ErrBucketNotFound)
}

func TestScan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		useTx   bool
		prefix  string
		wantErr string
		want    []testItem
	}{
		{
			name:   "matches by prefix in key order",
			useTx:  true,
			prefix: "a/",
			want:   []testItem{{ID: "a/1", Value: 1}, {ID: "a/2", Value: 2}},
		},
		{
			name:   "no matches",
			useTx:  true,
			prefix: "z/",
			want:   nil,
		},
		{
			name:   "auto querier cursor unsupported returns empty",
			useTx:  false,
			prefix: "a/",
			want:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDB(t, "items")
			putRaw(t, db, "items", "a/1", `{"id":"a/1","value":1}`)
			putRaw(t, db, "items", "a/2", `{"id":"a/2","value":2}`)
			putRaw(t, db, "items", "b/1", `{"id":"b/1","value":3}`)
			mgr := bbolt.NewManager(db)

			var (
				got []testItem
				err error
			)

			if tt.useTx {
				err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
					var scanErr error
					got, scanErr = bbolt.Scan[testItem](mgr.GetQuerier(ctx), "items", []byte(tt.prefix))

					return scanErr
				})
			} else {
				got, err = bbolt.Scan[testItem](mgr.GetQuerier(t.Context()), "items", []byte(tt.prefix))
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

func TestScanWithCodec_DecodeError(t *testing.T) {
	t.Parallel()

	db := newTestDB(t, "items")
	putRaw(t, db, "items", "a/1", "irrelevant")
	mgr := bbolt.NewManager(db)

	err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
		_, scanErr := bbolt.ScanWithCodec[testItem](mgr.GetQuerier(ctx), "items", []byte("a/"), failCodec[testItem]{})

		return scanErr
	})
	require.ErrorContains(t, err, `decode "a/1": unmarshal fail`)
}

func TestEach(t *testing.T) {
	t.Parallel()

	errStop := errors.New("stop")

	tests := []struct {
		name     string
		useTx    bool
		bucket   string
		prefix   []byte
		stopAt   string
		seedBad  bool
		errIs    error
		wantErr  string
		wantKeys []string
		want     []testItem
	}{
		{
			name:     "nil prefix visits all in key order outside a tx",
			bucket:   "items",
			wantKeys: []string{"a/1", "a/2", "b/1"},
			want:     []testItem{{ID: "a/1", Value: 1}, {ID: "a/2", Value: 2}, {ID: "b/1", Value: 3}},
		},
		{
			name:     "nil prefix visits all inside a tx",
			useTx:    true,
			bucket:   "items",
			wantKeys: []string{"a/1", "a/2", "b/1"},
			want:     []testItem{{ID: "a/1", Value: 1}, {ID: "a/2", Value: 2}, {ID: "b/1", Value: 3}},
		},
		{
			name:     "prefix inside a tx visits matching keys only",
			useTx:    true,
			bucket:   "items",
			prefix:   []byte("a/"),
			wantKeys: []string{"a/1", "a/2"},
			want:     []testItem{{ID: "a/1", Value: 1}, {ID: "a/2", Value: 2}},
		},
		{
			name:   "prefix with no matches visits nothing",
			useTx:  true,
			bucket: "items",
			prefix: []byte("z/"),
		},
		{
			name:   "prefix outside a tx visits nothing",
			bucket: "items",
			prefix: []byte("a/"),
		},
		{
			name:     "fn error stops iteration and is returned",
			useTx:    true,
			bucket:   "items",
			stopAt:   "a/2",
			errIs:    errStop,
			wantKeys: []string{"a/1", "a/2"},
			want:     []testItem{{ID: "a/1", Value: 1}, {ID: "a/2", Value: 2}},
		},
		{
			name:     "fn error stops prefixed iteration and is returned",
			useTx:    true,
			bucket:   "items",
			prefix:   []byte("a/"),
			stopAt:   "a/1",
			errIs:    errStop,
			wantKeys: []string{"a/1"},
			want:     []testItem{{ID: "a/1", Value: 1}},
		},
		{
			name:    "decode error names the key",
			useTx:   true,
			bucket:  "items",
			prefix:  []byte("c/"),
			seedBad: true,
			wantErr: `decode "c/1": json unmarshal:`,
		},
		{
			name:   "missing bucket without prefix",
			bucket: "absent",
			errIs:  bbolt.ErrBucketNotFound,
		},
		{
			name:   "missing bucket with prefix visits nothing",
			useTx:  true,
			bucket: "absent",
			prefix: []byte("a/"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := seedEachDB(t, tt.seedBad)

			var (
				gotKeys []string
				got     []testItem
			)

			visit := func(key []byte, v testItem) error {
				gotKeys = append(gotKeys, string(key))
				got = append(got, v)
				if string(key) == tt.stopAt {
					return errStop
				}

				return nil
			}

			err := runEach(t.Context(), mgr, tt.useTx, tt.bucket, tt.prefix, visit)

			assert.Equal(t, tt.wantKeys, gotKeys)
			assert.Equal(t, tt.want, got)
			assertEachErr(t, err, tt.errIs, tt.wantErr)
		})
	}
}

// seedEachDB returns a manager over a bucket holding a/1, a/2 and b/1, plus an
// undecodable c/1 when bad is set.
func seedEachDB(t *testing.T, bad bool) bbolt.Manager {
	t.Helper()

	db := newTestDB(t, "items")
	putRaw(t, db, "items", "a/1", `{"id":"a/1","value":1}`)
	putRaw(t, db, "items", "a/2", `{"id":"a/2","value":2}`)
	putRaw(t, db, "items", "b/1", `{"id":"b/1","value":3}`)

	if bad {
		putRaw(t, db, "items", "c/1", "not-json")
	}

	return bbolt.NewManager(db)
}

// runEach calls Each inside a read transaction when inTx is set, and on the
// auto-committing querier otherwise.
func runEach(
	ctx context.Context,
	mgr bbolt.Manager,
	inTx bool,
	bucket string,
	prefix []byte,
	fn func(key []byte, v testItem) error,
) error {
	each := func(ctx context.Context) error {
		return bbolt.Each(mgr.GetQuerier(ctx), bucket, prefix, fn)
	}

	if inTx {
		return mgr.WithReadTx(ctx, each)
	}

	return each(ctx)
}

func assertEachErr(t *testing.T, err, errIs error, wantErr string) {
	t.Helper()

	switch {
	case errIs != nil:
		require.ErrorIs(t, err, errIs)
	case wantErr != "":
		require.ErrorContains(t, err, wantErr)
	default:
		require.NoError(t, err)
	}
}

func TestEachWithCodec_DecodeError(t *testing.T) {
	t.Parallel()

	db := newTestDB(t, "items")
	putRaw(t, db, "items", "a", "irrelevant")
	mgr := bbolt.NewManager(db)

	err := bbolt.EachWithCodec(
		mgr.GetQuerier(t.Context()), "items", nil, failCodec[testItem]{},
		func([]byte, testItem) error { return nil },
	)
	require.ErrorContains(t, err, `decode "a": unmarshal fail`)
}
