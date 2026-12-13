package session_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	sessionrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/session"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestRepository_PurgeBefore(t *testing.T) {
	t.Parallel()

	cutoff := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		limit       int
		wantBatches int
		wantDeleted int
		wantKept    []string
		wantIndex   []string
	}{
		{
			name:        "one batch covers the whole bucket",
			limit:       100,
			wantBatches: 1,
			wantDeleted: 3,
			wantKept:    []string{"s3", "s4", "s5"},
			wantIndex:   []string{"user-a\x00s3", "user-b\x00s4", "user-b\x00s5"},
		},
		{
			name:        "batches of two resume after a deleted key",
			limit:       2,
			wantBatches: 3,
			wantDeleted: 3,
			wantKept:    []string{"s3", "s4", "s5"},
			wantIndex:   []string{"user-a\x00s3", "user-b\x00s4", "user-b\x00s5"},
		},
		{
			name:        "batches of one",
			limit:       1,
			wantBatches: 6,
			wantDeleted: 3,
			wantKept:    []string{"s3", "s4", "s5"},
			wantIndex:   []string{"user-a\x00s3", "user-b\x00s4", "user-b\x00s5"},
		},
		{
			name:        "a limit below one examines nothing",
			limit:       0,
			wantBatches: 1,
			wantDeleted: 0,
			wantKept:    []string{"s1", "s2", "s3", "s4", "s5", "s6"},
			wantIndex: []string{
				"user-a\x00s1", "user-a\x00s2", "user-a\x00s3",
				"user-b\x00s4", "user-b\x00s5", "user-b\x00s6",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, mgr := newRepo(t)
			seedPurgeSessions(t, repo, cutoff)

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
			assert.Equal(t, tt.wantKept, bucketKeys(t, mgr, "sessions"))
			assert.Equal(t, tt.wantIndex, bucketKeys(t, mgr, "sessions_by_user"), "no orphan index entries")

			for _, user := range []string{"user-a", "user-b"} {
				all, err := repo.ListByUser(t.Context(), user)
				require.NoError(t, err)

				active, err := repo.ListActiveByUser(t.Context(), user)
				require.NoError(t, err)

				for _, s := range all {
					assert.Contains(t, tt.wantKept, s.ID)
				}

				for _, s := range active {
					assert.Contains(t, tt.wantKept, s.ID)
				}
			}
		})
	}
}

func TestRepository_PurgeBefore_BatchNext(t *testing.T) {
	t.Parallel()

	cutoff := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	repo, _ := newRepo(t)
	seedPurgeSessions(t, repo, cutoff)

	// s1 and s2 both ended: the batch deletes them and resumes after s2.
	got, err := repo.PurgeBefore(t.Context(), cutoff, "", 2)
	require.NoError(t, err)
	assert.Equal(t, storage.PurgeBatch{Deleted: 2, Next: "s2"}, got)

	// s2 is gone now; the walk still resumes on s3.
	got, err = repo.PurgeBefore(t.Context(), cutoff, "s2", 2)
	require.NoError(t, err)
	assert.Equal(t, storage.PurgeBatch{Deleted: 0, Next: "s4"}, got)

	got, err = repo.PurgeBefore(t.Context(), cutoff, "s4", 2)
	require.NoError(t, err)
	assert.Equal(t, storage.PurgeBatch{Deleted: 1, Next: ""}, got)
}

func TestRepository_PurgeBefore_JoinsCallerTx(t *testing.T) {
	t.Parallel()

	cutoff := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	errRollback := errors.New("rollback")

	repo, mgr := newRepo(t)
	seedPurgeSessions(t, repo, cutoff)

	err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
		batch, err := repo.PurgeBefore(ctx, cutoff, "", 100)
		require.NoError(t, err)
		assert.Equal(t, 3, batch.Deleted)

		return errRollback
	})
	require.ErrorIs(t, err, errRollback)

	// The caller's rollback undid the purge: rows and index entries are back.
	assert.Equal(t, []string{"s1", "s2", "s3", "s4", "s5", "s6"}, bucketKeys(t, mgr, "sessions"))
	assert.Len(t, bucketKeys(t, mgr, "sessions_by_user"), 6)
}

// seedPurgeSessions stores six sessions around cutoff, in key order:
// s1 expired before it, s2 revoked before it (expiring later), s3 live, s4
// revoked after it, s5 expiring exactly at it, s6 expired before it.
func seedPurgeSessions(t *testing.T, repo *sessionrepo.Repository, cutoff time.Time) {
	t.Helper()

	revokedBefore := cutoff.Add(-time.Hour)
	revokedAfter := cutoff.Add(time.Minute)

	for _, s := range []*domain.Session{
		newSession(t, "s1", "user-a", func(s *domain.Session) { s.ExpiresAt = cutoff.Add(-2 * time.Hour) }),
		newSession(t, "s2", "user-a", func(s *domain.Session) {
			s.ExpiresAt = cutoff.Add(24 * time.Hour)
			s.RevokedAt = &revokedBefore
		}),
		newSession(t, "s3", "user-a", func(s *domain.Session) { s.ExpiresAt = cutoff.Add(time.Hour) }),
		newSession(t, "s4", "user-b", func(s *domain.Session) {
			s.ExpiresAt = cutoff.Add(24 * time.Hour)
			s.RevokedAt = &revokedAfter
		}),
		newSession(t, "s5", "user-b", func(s *domain.Session) { s.ExpiresAt = cutoff }),
		newSession(t, "s6", "user-b", func(s *domain.Session) { s.ExpiresAt = cutoff.Add(-time.Second) }),
	} {
		require.NoError(t, repo.Create(t.Context(), s))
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
