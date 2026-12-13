package pat_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	patrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/pat"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestEventRepository_PurgeBefore(t *testing.T) {
	t.Parallel()

	// testNow is the cutoff. Old: e1, e3, e5. Kept: e2, e4 (after), e6 (at it).
	tests := []struct {
		name        string
		limit       int
		wantBatches int
		wantDeleted int
		wantEvents  []string
		wantByPAT   []string
		wantListed  map[string][]string
	}{
		{
			name:        "one batch covers the whole bucket",
			limit:       100,
			wantBatches: 1,
			wantDeleted: 3,
			wantEvents:  []string{"e2", "e4", "e6"},
			wantByPAT:   []string{"p1\x00e2", "p2\x00e4", "p2\x00e6"},
			wantListed:  map[string][]string{"p1": {"e2"}, "p2": {"e6", "e4"}},
		},
		{
			name:        "batches of two",
			limit:       2,
			wantBatches: 3,
			wantDeleted: 3,
			wantEvents:  []string{"e2", "e4", "e6"},
			wantByPAT:   []string{"p1\x00e2", "p2\x00e4", "p2\x00e6"},
			wantListed:  map[string][]string{"p1": {"e2"}, "p2": {"e6", "e4"}},
		},
		{
			name:        "batches of four",
			limit:       4,
			wantBatches: 2,
			wantDeleted: 3,
			wantEvents:  []string{"e2", "e4", "e6"},
			wantByPAT:   []string{"p1\x00e2", "p2\x00e4", "p2\x00e6"},
			wantListed:  map[string][]string{"p1": {"e2"}, "p2": {"e6", "e4"}},
		},
		{
			name:        "a limit below one examines nothing",
			limit:       0,
			wantBatches: 1,
			wantDeleted: 0,
			wantEvents:  []string{"e1", "e2", "e3", "e4", "e5", "e6"},
			wantByPAT:   []string{"p1\x00e1", "p1\x00e2", "p2\x00e3", "p2\x00e4", "p2\x00e5", "p2\x00e6"},
			wantListed:  map[string][]string{"p1": {"e1", "e2"}, "p2": {"e5", "e3", "e6", "e4"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := newManager(t)
			repo := patrepo.NewEventRepository(mgr)

			for _, e := range []*domain.PATEvent{
				newPATEvent("e1", "p1", domain.PATEventCreated, -48*time.Hour),
				newPATEvent("e2", "p1", domain.PATEventUsed, time.Hour),
				newPATEvent("e3", "p2", domain.PATEventCreated, -time.Millisecond),
				newPATEvent("e4", "p2", domain.PATEventUsed, time.Minute),
				newPATEvent("e5", "p2", domain.PATEventUsed, -time.Hour),
				newPATEvent("e6", "p2", domain.PATEventUsed, 0),
			} {
				require.NoError(t, repo.Append(t.Context(), e))
			}

			var (
				after   string
				batches int
				deleted int
			)

			for {
				batch, err := repo.PurgeBefore(t.Context(), testNow, after, tt.limit)
				require.NoError(t, err)

				batches++
				deleted += batch.Deleted

				if batch.Next == "" {
					break
				}

				require.Less(t, batches, 20, "the walk must end")

				after = batch.Next
			}

			assert.Equal(t, tt.wantBatches, batches)
			assert.Equal(t, tt.wantDeleted, deleted)
			assert.Equal(t, tt.wantEvents, bucketKeys(t, mgr, "pat_events"))
			assert.Equal(t, tt.wantByPAT, bucketKeys(t, mgr, "pat_events_by_pat"), "no orphan index entries")

			for patID, want := range tt.wantListed {
				got, err := repo.ListByPAT(t.Context(), patID)
				require.NoError(t, err)

				ids := make([]string, 0, len(got))
				for _, e := range got {
					ids = append(ids, e.ID)
				}

				assert.Equal(t, want, ids, "events of %s", patID)
			}
		})
	}
}

// bucketKeys returns every key of bucket in key order, read directly so that
// orphaned index entries — which the List methods silently skip — show up.
func bucketKeys(t *testing.T, mgr pkgbbolt.Manager, bucket string) []string {
	t.Helper()

	keys := []string{}

	err := mgr.WithReadTx(t.Context(), func(ctx context.Context) error {
		return mgr.GetQuerier(ctx).Bucket(bucket).ForEach(func(k, _ []byte) error {
			keys = append(keys, string(k))

			return nil
		})
	})
	require.NoError(t, err)

	return keys
}
