package session_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	sessionrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/session"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestEventRepository_PurgeBefore(t *testing.T) {
	t.Parallel()

	cutoff := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	keptEvents := []string{"e2", "e4", "e5"}
	keptBySession := []string{"sess-1\x00e2", "sess-2\x00e4", "sess-3\x00e5"}
	keptByUser := []string{"user-a\x00e2", "user-b\x00e4", "user-b\x00e5"}

	tests := []struct {
		name          string
		limit         int
		wantBatches   int
		wantDeleted   int
		wantEvents    []string
		wantBySession []string
		wantByUser    []string
	}{
		{
			name:          "one batch covers the whole bucket",
			limit:         100,
			wantBatches:   1,
			wantDeleted:   3,
			wantEvents:    keptEvents,
			wantBySession: keptBySession,
			wantByUser:    keptByUser,
		},
		{
			name:          "batches of two",
			limit:         2,
			wantBatches:   3,
			wantDeleted:   3,
			wantEvents:    keptEvents,
			wantBySession: keptBySession,
			wantByUser:    keptByUser,
		},
		{
			name:          "batches of one",
			limit:         1,
			wantBatches:   6,
			wantDeleted:   3,
			wantEvents:    keptEvents,
			wantBySession: keptBySession,
			wantByUser:    keptByUser,
		},
		{
			name:        "a limit below one examines nothing",
			limit:       0,
			wantBatches: 1,
			wantDeleted: 0,
			wantEvents:  []string{"e1", "e2", "e3", "e4", "e5", "e6"},
			wantBySession: []string{
				"sess-1\x00e1", "sess-1\x00e2", "sess-2\x00e3",
				"sess-2\x00e4", "sess-3\x00e5", "sess-3\x00e6",
			},
			wantByUser: []string{
				"user-a\x00e1", "user-a\x00e2", "user-b\x00e3",
				"user-b\x00e4", "user-b\x00e5", "user-b\x00e6",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, mgr := newPurgeEventRepo(t)

			// Old: e1, e3, e6 (before cutoff). Kept: e2, e4 (after), e5 (at cutoff).
			for _, e := range []*domain.SessionEvent{
				newEvent(t, "e1", "sess-1", "user-a", atTime(cutoff.Add(-48*time.Hour))),
				newEvent(t, "e2", "sess-1", "user-a", atTime(cutoff.Add(time.Hour))),
				newEvent(t, "e3", "sess-2", "user-b", atTime(cutoff.Add(-time.Millisecond))),
				newEvent(t, "e4", "sess-2", "user-b", atTime(cutoff.Add(time.Minute))),
				newEvent(t, "e5", "sess-3", "user-b", atTime(cutoff)),
				newEvent(t, "e6", "sess-3", "user-b", atTime(cutoff.Add(-time.Hour))),
			} {
				require.NoError(t, repo.Append(t.Context(), e))
			}

			var (
				after   string
				batches int
				deleted int
			)

			for {
				batch, err := repo.PurgeBefore(t.Context(), cutoff, after, tt.limit)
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
			assert.Equal(t, tt.wantEvents, bucketKeys(t, mgr, "session_events"))
			assert.Equal(t, tt.wantBySession, bucketKeys(t, mgr, "session_events_by_session"), "no orphan entries")
			assert.Equal(t, tt.wantByUser, bucketKeys(t, mgr, "session_events_by_user"), "no orphan entries")

			for _, sess := range []string{"sess-1", "sess-2", "sess-3"} {
				got, err := repo.ListBySession(t.Context(), sess)
				require.NoError(t, err)

				for _, e := range got {
					assert.Contains(t, tt.wantEvents, e.ID)
				}
			}

			for _, user := range []string{"user-a", "user-b"} {
				got, err := repo.ListByUser(t.Context(), user, 0, 0)
				require.NoError(t, err)

				for _, e := range got {
					assert.Contains(t, tt.wantEvents, e.ID)
				}
			}
		})
	}
}

func newPurgeEventRepo(t *testing.T) (*sessionrepo.EventRepository, pkgbbolt.Manager) {
	t.Helper()

	store, err := bbolt.Open(filepath.Join(t.TempDir(), "elara.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	mgr := pkgbbolt.NewManager(store.DB())

	return sessionrepo.NewEventRepository(mgr), mgr
}

func atTime(ts time.Time) func(*domain.SessionEvent) {
	return func(e *domain.SessionEvent) { e.Timestamp = ts }
}
