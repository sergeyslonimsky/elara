package config

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// TestRepository_PruneHistory_MigratedStore prunes a store that started in the
// pre-record format: legacy changelog entries without records, 8-byte
// changelog keys and seeded records go when superseded below the boundary,
// value-only `history` rows at or below it go, and reads at the boundary still
// answer.
func TestRepository_PruneHistory_MigratedStore(t *testing.T) {
	t.Parallel()

	repo := newPreRecordRepo(t)
	ctx := t.Context()

	// Re-key /a's last legacy change (rev 6, the one the migration seeds its
	// record at) to the 8-byte layout, so superseding that seeded record has
	// to remove an 8-byte changelog key.
	err := repo.dbm.WithTx(ctx, func(ctx context.Context) error {
		changelog := repo.dbm.GetQuerier(ctx).Bucket(bucketChangelog)
		wide := changelogKey(domain.Revision{Main: 6})
		v := append([]byte(nil), changelog.Get(wide)...)

		if err := changelog.Delete(wide); err != nil {
			return err
		}

		return changelog.Put(keyenc.RevisionBytes(6), v)
	})
	require.NoError(t, err)

	_, err = repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)

	r7 := putKey(t, repo, "/a", "a7")
	r8 := putKey(t, repo, "/a", "a8")
	r9 := putKey(t, repo, "/c", "c9")

	bRange := domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/b"})
	_, r10, err := repo.DeleteRangeKeys(ctx, bRange, false)
	require.NoError(t, err)

	r11 := putKey(t, repo, "/c", "c11")
	require.Equal(t, []int64{7, 8, 9, 10, 11}, []int64{r7, r8, r9, r10, r11}, "fixture sanity")

	all := domaintest.NamespaceKeyRange("ns")
	wantAt := map[int64][]*domain.KVPair{}

	for _, rev := range []int64{0, 10, 11} {
		kvs, _, err := repo.RangeQuery(ctx, all, 0, rev, false)
		require.NoError(t, err)

		wantAt[rev] = kvs
	}

	compacted, err := repo.AdvanceCompactRevision(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, int64(10), compacted)

	// Small batches drive both phases across several calls.
	for calls := 0; ; calls++ {
		require.Less(t, calls, 100, "PruneHistory never reported done")

		done, err := repo.PruneHistory(ctx, 10, 2)
		require.NoError(t, err)

		if done {
			break
		}
	}

	// /b's delete is at the boundary itself, so its tombstone and the seeded
	// record it superseded stay until the boundary moves past it.
	wantRecords := map[string][]int64{"/a": {8}, "/b": {3, 10}, "/c": {9, 11}, "/gone": nil}
	for path, want := range wantRecords {
		records, err := repo.ListKeyRevisions(ctx, "ns", path)
		require.NoError(t, err)

		got := recordMainsOf(records)

		if want == nil {
			assert.Empty(t, got, path)

			continue
		}

		assert.Equal(t, want, got, path)
	}

	page, err := repo.ListRevisionRecords(ctx, 0, 1000, false)
	require.NoError(t, err)

	assert.Equal(t, []int64{3, 8, 9, 10, 11}, recordMainsOf(page.Records))

	assert.Equal(t, 5, changelogKeyCount(t, repo), "no legacy 8-byte or wide changelog key is left behind")
	assert.Empty(t, legacyHistoryKeysAtOrBelow(t, repo, 10),
		"value-only history rows at or below the boundary are gone")
	assert.Nil(t, sysRaw(t, repo, sysPruneHistoryCursorName), "a finished history scan clears its cursor")

	for rev, want := range wantAt {
		got, _, err := repo.RangeQuery(ctx, all, 0, rev, false)
		require.NoError(t, err)
		assert.Equal(t, want, got, "read at revision %d", rev)
	}
}

func putKey(t *testing.T, repo *Repository, path, value string) int64 {
	t.Helper()

	_, rev, err := repo.PutKey(t.Context(), "ns", path, []byte(value), domain.LeaseAssignment{})
	require.NoError(t, err)

	return rev
}

func countKeys(b bbolt.Bucket) int {
	var n int

	c := b.Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		n++
	}

	return n
}

func changelogKeyCount(t *testing.T, repo *Repository) int {
	t.Helper()

	var n int

	err := repo.dbm.WithReadTx(t.Context(), func(ctx context.Context) error {
		n = countKeys(repo.dbm.GetQuerier(ctx).Bucket(bucketChangelog))

		return nil
	})
	require.NoError(t, err)

	return n
}

// legacyHistoryKeysAtOrBelow returns the value-only `history` keys whose
// revision is at or below upTo.
func legacyHistoryKeysAtOrBelow(t *testing.T, repo *Repository, upTo int64) [][]byte {
	t.Helper()

	var keys [][]byte

	for _, k := range legacyHistoryKeys(t, repo) {
		if keyenc.ParseRevision(k[len(k)-keyenc.RevisionSize:]) <= upTo {
			keys = append(keys, k)
		}
	}

	return keys
}

// TestRepository_PruneHistory_LegacyHistoryEmptied prunes a migrated store at
// or past the migration marker: the value-only `history` bucket ends empty, the
// completed scan records the marker as its bound, and the history of revisions
// above the boundary still answers.
func TestRepository_PruneHistory_LegacyHistoryEmptied(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		upTo     int64
		wantRevs []int64
	}{
		{name: "upTo at the marker", upTo: 6, wantRevs: []int64{7, 8, 9}},
		{name: "upTo past the marker", upTo: 8, wantRevs: []int64{8, 9}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreRecordRepo(t)
			ctx := t.Context()

			_, err := repo.MigrateRevisionRecords(ctx)
			require.NoError(t, err)

			values := map[int64]string{}
			for _, v := range []string{"a7", "a8", "a9"} {
				values[putKey(t, repo, "/a", v)] = v
			}

			require.Equal(t, map[int64]string{7: "a7", 8: "a8", 9: "a9"}, values, "fixture sanity")

			_, err = repo.AdvanceCompactRevision(ctx, tt.upTo)
			require.NoError(t, err)

			legacyPruneUntilDone(t, repo, tt.upTo, 2)

			assert.Empty(t, legacyHistoryKeys(t, repo), "value-only history rows are all gone")
			assert.Equal(t, int64(6), sysRevision(t, repo, sysPruneHistoryBoundName), "bound is capped at the marker")
			assert.Nil(t, sysRaw(t, repo, sysPruneHistoryCursorName), "a finished scan clears its cursor")

			entries, err := repo.GetConfigHistory(ctx, "/a", "ns", 100)
			require.NoError(t, err)

			listed := make([]int64, 0, len(entries))
			for _, e := range entries {
				listed = append(listed, e.Revision)
			}

			assert.Subset(t, listed, tt.wantRevs)

			for _, rev := range tt.wantRevs {
				entry, err := repo.GetAtRevision(ctx, "/a", "ns", rev)
				require.NoError(t, err, "revision %d", rev)
				assert.Equal(t, rev, entry.Revision)
				assert.Equal(t, values[rev], entry.Content, "revision %d", rev)
			}
		})
	}
}

// TestRepository_PruneHistory_SkipsCompletedLegacyScan is the regression for
// rescanning the whole `history` bucket on every pass: once a scan completed
// at the marker, a later pass at the same or a larger boundary must not touch
// the bucket. A planted row below the boundary proves it: a scan would delete
// it.
func TestRepository_PruneHistory_SkipsCompletedLegacyScan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		laterUpTo int64
	}{
		{name: "same upTo", laterUpTo: 7},
		{name: "larger upTo", laterUpTo: 9},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := newPreRecordRepo(t)
			ctx := t.Context()

			_, err := repo.MigrateRevisionRecords(ctx)
			require.NoError(t, err)

			putKey(t, repo, "/a", "a7")
			putKey(t, repo, "/a", "a8")
			putKey(t, repo, "/c", "c9")

			_, err = repo.AdvanceCompactRevision(ctx, 7)
			require.NoError(t, err)

			legacyPruneUntilDone(t, repo, 7, 100)
			require.Empty(t, legacyHistoryKeys(t, repo))

			planted := historyKey("ns", "/x", 1)
			putHistoryRow(t, repo, planted)

			_, err = repo.AdvanceCompactRevision(ctx, tt.laterUpTo)
			require.NoError(t, err)

			done, err := repo.PruneHistory(ctx, tt.laterUpTo, 100)
			require.NoError(t, err)

			assert.True(t, done)
			assert.Equal(t, [][]byte{planted}, legacyHistoryKeys(t, repo), "the bucket was not scanned again")
			assert.Equal(t, int64(6), sysRevision(t, repo, sysPruneHistoryBoundName))
		})
	}
}

// TestRepository_PruneHistory_LegacyScanBelowMarker covers boundaries below the
// migration marker: each advance of the boundary scans once, and a repeated
// pass at the same boundary skips the bucket.
func TestRepository_PruneHistory_LegacyScanBelowMarker(t *testing.T) {
	t.Parallel()

	repo := newPreRecordRepo(t)
	ctx := t.Context()

	_, err := repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)

	require.ElementsMatch(t, [][]byte{
		historyKey("ns", "/gone", 1),
		historyKey("ns", "/a", 2),
		historyKey("ns", "/b", 3),
		historyKey("ns", "/a", 4),
		historyKey("ns", "/a", 6),
	}, legacyHistoryKeys(t, repo), "fixture sanity")

	// First advance: rows at or below 2 go.
	legacyPruneUntilDone(t, repo, 2, 100)

	assert.ElementsMatch(t, [][]byte{
		historyKey("ns", "/b", 3),
		historyKey("ns", "/a", 4),
		historyKey("ns", "/a", 6),
	}, legacyHistoryKeys(t, repo))
	assert.Equal(t, int64(2), sysRevision(t, repo, sysPruneHistoryBoundName))

	// Same boundary again: no scan, so the planted row survives.
	planted := historyKey("ns", "/x", 1)
	putHistoryRow(t, repo, planted)

	done, err := repo.PruneHistory(ctx, 2, 100)
	require.NoError(t, err)
	assert.True(t, done)
	assert.Contains(t, legacyHistoryKeys(t, repo), planted, "a repeated boundary skips the scan")

	// Second advance, still below the marker: scans again.
	legacyPruneUntilDone(t, repo, 4, 100)

	assert.Equal(t, [][]byte{historyKey("ns", "/a", 6)}, legacyHistoryKeys(t, repo))
	assert.Equal(t, int64(4), sysRevision(t, repo, sysPruneHistoryBoundName))
}

// TestRepository_PruneHistory_LegacyScanKeepsStartingBound spreads one scan
// over several calls and raises upTo mid-scan: the scan finishes at the bound
// it started with and records that bound, so rows between the two boundaries
// wait for the next scan.
func TestRepository_PruneHistory_LegacyScanKeepsStartingBound(t *testing.T) {
	t.Parallel()

	repo := newPreRecordRepo(t)
	ctx := t.Context()

	_, err := repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)

	// Drive upTo=2 with single-entry batches until the history scan is under
	// way but not finished.
	for calls := 0; sysRaw(t, repo, sysPruneHistoryCursorName) == nil; calls++ {
		require.Less(t, calls, 100, "history scan never started")

		done, err := repo.PruneHistory(ctx, 2, 1)
		require.NoError(t, err)
		require.False(t, done, "the scan must span calls for this test")
	}

	assert.Equal(t, int64(2), sysRevision(t, repo, sysPruneHistoryBoundName), "a started scan records its bound")

	// Raise the boundary mid-scan and finish.
	legacyPruneUntilDone(t, repo, 5, 1)

	assert.Equal(t, int64(2), sysRevision(t, repo, sysPruneHistoryBoundName), "the scan keeps its starting bound")
	assert.ElementsMatch(t, [][]byte{
		historyKey("ns", "/b", 3),
		historyKey("ns", "/a", 4),
		historyKey("ns", "/a", 6),
	}, legacyHistoryKeys(t, repo), "rows above the starting bound survive the scan")

	// The raised boundary is now past the recorded bound, so the next pass
	// scans up to it.
	legacyPruneUntilDone(t, repo, 5, 1)

	assert.Equal(t, int64(5), sysRevision(t, repo, sysPruneHistoryBoundName))
	assert.Equal(t, [][]byte{historyKey("ns", "/a", 6)}, legacyHistoryKeys(t, repo))
}

// TestRepository_PruneHistory_LegacyScanRestartsAtLowerBound is the regression
// for a scan in progress finishing at its starting bound after the caller
// lowered upTo: the rest of that scan would delete rows above what the caller
// allows, so it restarts at the lower bound instead.
func TestRepository_PruneHistory_LegacyScanRestartsAtLowerBound(t *testing.T) {
	t.Parallel()

	repo := newPreRecordRepo(t)
	ctx := t.Context()

	_, err := repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)

	// Drive upTo=5 with single-entry batches until the history scan is under
	// way but not finished.
	for calls := 0; sysRaw(t, repo, sysPruneHistoryCursorName) == nil; calls++ {
		require.Less(t, calls, 100, "history scan never started")

		done, err := repo.PruneHistory(ctx, 5, 1)
		require.NoError(t, err)
		require.False(t, done, "the scan must span calls for this test")
	}

	require.Equal(t, int64(5), sysRevision(t, repo, sysPruneHistoryBoundName), "fixture sanity: scan started at 5")

	var (
		above []int64 // revisions of rows in 3..5 the interrupted scan had not reached
		want  [][]byte
	)

	for _, k := range legacyHistoryKeys(t, repo) {
		rev := keyenc.ParseRevision(k[len(k)-keyenc.RevisionSize:])
		if rev > 2 {
			want = append(want, k)
		}

		if rev > 2 && rev <= 5 {
			above = append(above, rev)
		}
	}

	require.NotEmpty(t, above, "fixture sanity: rows between the two bounds are still there")

	legacyPruneUntilDone(t, repo, 2, 1)

	assert.ElementsMatch(t, want, legacyHistoryKeys(t, repo), "rows above the lowered bound survive")
	assert.Equal(t, int64(2), sysRevision(t, repo, sysPruneHistoryBoundName), "the scan restarted at the lower bound")
	assert.Nil(t, sysRaw(t, repo, sysPruneHistoryCursorName), "a finished scan clears its cursor")
}

// TestRepository_PruneHistory_LossyLegacyChangelogEntry covers a changelog
// entry written before entries kept a key's exact bytes: the change to "/\xff"
// is named "/�", which is another key. Pruning that entry must not take
// the other key's records, because no record of "/�" is at its revision.
func TestRepository_PruneHistory_LossyLegacyChangelogEntry(t *testing.T) {
	t.Parallel()

	const (
		valid   = "/�"
		invalid = "/\xff"
	)

	repo, mgr := newReconcileRepo(t, false)
	ctx := t.Context()

	validRev := putKey(t, repo, valid, "valid")
	invalidRev := putKey(t, repo, invalid, "invalid")
	putKey(t, repo, "/z", "z1")
	compacted := putKey(t, repo, "/z", "z2")

	// Rewrite the "/\xff" entry as an older binary stored it: strings only.
	err := mgr.WithTx(ctx, func(ctx context.Context) error {
		q := mgr.GetQuerier(ctx)
		key := changelogKey(domain.Revision{Main: invalidRev})

		e, err := bbolt.Get[internal.ChangelogEntry](q, bucketChangelog, key)
		if err != nil {
			return err
		}

		require.Equal(t, []byte(invalid), e.RawPath, "fixture sanity: the entry kept the exact bytes")

		e.RawPath = nil

		return bbolt.Put(q, bucketChangelog, key, e)
	})
	require.NoError(t, err)

	_, err = repo.AdvanceCompactRevision(ctx, compacted)
	require.NoError(t, err)
	legacyPruneUntilDone(t, repo, compacted, 1000)

	for _, tt := range []struct {
		path string
		want []int64
	}{
		{path: valid, want: []int64{validRev}},
		{path: invalid, want: []int64{invalidRev}},
	} {
		records, err := repo.ListKeyRevisions(ctx, "ns", tt.path)
		require.NoError(t, err)
		assert.Equal(t, tt.want, recordMainsOf(records), "records of %q", tt.path)
	}
}

func legacyPruneUntilDone(t *testing.T, repo *Repository, upTo int64, limit int) {
	t.Helper()

	for calls := 0; ; calls++ {
		require.Less(t, calls, 1000, "PruneHistory never reported done")

		done, err := repo.PruneHistory(t.Context(), upTo, limit)
		require.NoError(t, err)

		if done {
			return
		}
	}
}

func legacyHistoryKeys(t *testing.T, repo *Repository) [][]byte {
	t.Helper()

	var keys [][]byte

	err := repo.dbm.WithReadTx(t.Context(), func(ctx context.Context) error {
		c := repo.dbm.GetQuerier(ctx).Bucket(bucketHistory).Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			keys = append(keys, bytes.Clone(k))
		}

		return nil
	})
	require.NoError(t, err)

	return keys
}

func putHistoryRow(t *testing.T, repo *Repository, key []byte) {
	t.Helper()

	err := repo.dbm.WithTx(t.Context(), func(ctx context.Context) error {
		return repo.dbm.GetQuerier(ctx).Bucket(bucketHistory).Put(key, []byte("planted"))
	})
	require.NoError(t, err)
}

func sysRaw(t *testing.T, repo *Repository, name string) []byte {
	t.Helper()

	var v []byte

	err := repo.dbm.WithReadTx(t.Context(), func(ctx context.Context) error {
		v = bytes.Clone(repo.dbm.GetQuerier(ctx).Bucket(bucketSys).Get([]byte(name)))

		return nil
	})
	require.NoError(t, err)

	return v
}

func sysRevision(t *testing.T, repo *Repository, name string) int64 {
	t.Helper()

	return keyenc.ParseRevision(sysRaw(t, repo, name))
}

func recordMainsOf(records []*domain.RevisionRecord) []int64 {
	mains := make([]int64, 0, len(records))
	for _, rec := range records {
		mains = append(mains, rec.Rev.Main)
	}

	return mains
}
