package config

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// TestRepository_PruneHistory_MigratedStore prunes a store that started in the
// pre-record format: legacy changelog entries without records, 8-byte
// changelog keys, seeded records and value-only `history` rows all go when
// they fall at or below the boundary, and reads at the boundary still answer.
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

		return changelog.Put(revisionBytes(6), v)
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

	wantRecords := map[string][]int64{"/a": {8}, "/b": nil, "/c": {9, 11}, "/gone": nil}
	for path, want := range wantRecords {
		records, err := repo.ListKeyRevisions(ctx, "ns", path)
		require.NoError(t, err)

		got := make([]int64, 0, len(records))
		for _, rec := range records {
			got = append(got, rec.Rev.Main)
		}

		if want == nil {
			assert.Empty(t, got, path)

			continue
		}

		assert.Equal(t, want, got, path)
	}

	page, err := repo.ListRevisionRecords(ctx, 0, 1000, false)
	require.NoError(t, err)

	changed := make([]int64, 0, len(page.Records))
	for _, rec := range page.Records {
		changed = append(changed, rec.Rev.Main)
	}

	assert.Equal(t, []int64{8, 9, 11}, changed)

	var (
		rawChangelog  int
		staleHistory  [][]byte
		historyCursor []byte
	)

	err = repo.dbm.WithReadTx(ctx, func(ctx context.Context) error {
		q := repo.dbm.GetQuerier(ctx)

		rawChangelog = countKeys(q.Bucket(bucketChangelog))

		c := q.Bucket(bucketHistory).Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			if parseRevision(k[len(k)-revisionSize:]) <= 10 {
				staleHistory = append(staleHistory, append([]byte(nil), k...))
			}
		}

		historyCursor = q.Bucket(bucketSys).Get([]byte(sysPruneHistoryCursorName))

		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, 3, rawChangelog, "no legacy 8-byte or wide changelog key is left behind")
	assert.Empty(t, staleHistory, "value-only history rows at or below the boundary are gone")
	assert.Nil(t, historyCursor, "a finished history scan clears its cursor")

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
