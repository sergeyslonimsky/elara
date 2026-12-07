package config

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestRevisionKeyCursor_ScansOnlyStoresWithNULPaths(t *testing.T) {
	t.Parallel()

	nulKey := []oldBinaryWrite{{typ: domain.EventTypeCreated, path: "/a\x00\x00b", value: "nul"}}

	tests := []struct {
		name string
		// setup opens the store and brings it to the state under test.
		setup       func(t *testing.T) *bbolt.DBManager
		wantScanned bool
	}{
		{
			name: "migrated store without NUL paths",
			setup: func(t *testing.T) *bbolt.DBManager {
				t.Helper()

				_, mgr := newReconcileRepo(t, true)

				return mgr
			},
		},
		{
			name: "migration of a legacy NUL path",
			setup: func(t *testing.T) *bbolt.DBManager {
				t.Helper()

				repo, mgr := newReconcileRepo(t, false)
				applyOldBinaryWrites(t, mgr, nulKey)

				_, err := repo.MigrateRevisionRecords(t.Context())
				require.NoError(t, err)

				return mgr
			},
			wantScanned: true,
		},
		{
			name: "old-binary NUL path written after migration, not reconciled yet",
			setup: func(t *testing.T) *bbolt.DBManager {
				t.Helper()

				_, mgr := newReconcileRepo(t, true)
				applyOldBinaryWrites(t, mgr, nulKey)

				return mgr
			},
		},
		{
			name: "old-binary NUL path written after migration, reconciled",
			setup: func(t *testing.T) *bbolt.DBManager {
				t.Helper()

				repo, mgr := newReconcileRepo(t, true)
				applyOldBinaryWrites(t, mgr, nulKey)

				_, err := repo.ReconcileRevisionRecords(t.Context())
				require.NoError(t, err)

				return mgr
			},
			wantScanned: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := tt.setup(t)

			err := mgr.WithReadTx(t.Context(), func(ctx context.Context) error {
				q := mgr.GetQuerier(ctx)

				flag := q.Bucket(bucketSys).Get([]byte(sysKVNULPathsName))
				cursor := revisionKeyCursor(q)

				if tt.wantScanned {
					assert.NotNil(t, flag, "NUL path flag")
					assert.IsType(t, &scannedKeyCursor{}, cursor)
				} else {
					assert.Nil(t, flag, "NUL path flag")
					assert.IsType(t, &recordKeyCursor{}, cursor)
				}

				return nil
			})
			require.NoError(t, err)
		})
	}
}

func TestScannedKeyCursor(t *testing.T) {
	t.Parallel()

	record := func(ns, path string, main int64) []byte {
		return revisionRecordKey(ns, path, domain.Revision{Main: main})
	}

	type seek struct {
		prefix []byte
		// want is the key Seek lands on and wantNext the one Next gives after
		// it; nil is the end.
		want     []byte
		wantNext []byte
	}

	tests := []struct {
		name    string
		records [][]byte
		want    [][]byte
		seeks   []seek
	}{
		{
			name:  "empty bucket",
			seeks: []seek{{prefix: configKey("ns", "/a")}},
		},
		{
			name: "interleaved records of NUL extensions",
			records: [][]byte{
				record("ns", "/a", 1),
				record("ns", "/a", 7),
				record("ns", "/a\x00\x00", 5),
				record("ns", "/a\x00\x00b", 6),
				record("ns", "/a\x00\x00b", 8),
				record("ns", "/b", 2),
				record("ns", "/b", 4),
				record("nt", "/x", 3),
				// Too short to be a record: skipped.
				[]byte("short"),
			},
			want: [][]byte{
				configKey("ns", "/a"),
				configKey("ns", "/a\x00\x00"),
				configKey("ns", "/a\x00\x00b"),
				configKey("ns", "/b"),
				configKey("nt", "/x"),
			},
			seeks: []seek{
				{
					prefix:   configKey("ns", "/a"),
					want:     configKey("ns", "/a"),
					wantNext: configKey("ns", "/a\x00\x00"),
				},
				{
					prefix:   configKey("ns", "/a\x00"),
					want:     configKey("ns", "/a\x00\x00"),
					wantNext: configKey("ns", "/a\x00\x00b"),
				},
				{
					prefix:   configKey("ns", "/a\x00\x00a"),
					want:     configKey("ns", "/a\x00\x00b"),
					wantNext: configKey("ns", "/b"),
				},
				{
					prefix: configKey("nt", "/x"),
					want:   configKey("nt", "/x"),
				},
				{prefix: configKey("nt", "/y")},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sc := newScannedKeyCursor(newCountingCursor(tt.records...))

			var got [][]byte

			for k, v := sc.First(); k != nil; k, v = sc.Next() {
				assert.Nil(t, v, "value of %q", k)

				got = append(got, k)
			}

			assert.Equal(t, tt.want, got, "First/Next")

			k, _ := sc.Next()
			assert.Nil(t, k, "Next past the end")

			for _, s := range tt.seeks {
				k, v := sc.Seek(s.prefix)
				assert.Equal(t, s.want, k, "Seek(%q)", s.prefix)
				assert.Nil(t, v, "value at Seek(%q)", s.prefix)

				next, _ := sc.Next()
				assert.Equal(t, s.wantNext, next, "Next after Seek(%q)", s.prefix)
			}
		})
	}
}
