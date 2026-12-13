//go:build integration

package authretention_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	patrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/pat"
	sessionrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/session"
	"github.com/sergeyslonimsky/elara/internal/usecase/authretention"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestService_Purge_Integration(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	longAgo := now.Add(-48 * time.Hour)

	store, err := bbolt.Open(filepath.Join(t.TempDir(), "elara.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	pkgManager := pkgbbolt.NewManager(store.DB())
	sessions := sessionrepo.NewRepository(pkgManager)
	sessionEvents := sessionrepo.NewEventRepository(pkgManager)
	patEvents := patrepo.NewEventRepository(pkgManager)
	svc := authretention.New(bbolt.NewManager(store.DB()), sessions, sessionEvents, patEvents)

	ctx := t.Context()

	for _, s := range []*domain.Session{
		testSession("s-live", "user-a", now.Add(time.Hour), nil),
		testSession("s-expired-old", "user-a", longAgo, nil),
		testSession("s-revoked-old", "user-b", now.Add(24*time.Hour), &longAgo),
		testSession("s-expired-recent", "user-b", now.Add(-10*time.Minute), nil),
	} {
		require.NoError(t, sessions.Create(ctx, s))
	}

	for _, e := range []*domain.SessionEvent{
		testSessionEvent("ev-old-1", "s-expired-old", "user-a", longAgo),
		testSessionEvent("ev-old-2", "s-revoked-old", "user-b", longAgo),
		testSessionEvent("ev-old-3", "s-live", "user-a", now.Add(-25*time.Hour)),
		testSessionEvent("ev-new-1", "s-live", "user-a", now.Add(-time.Hour)),
		testSessionEvent("ev-new-2", "s-expired-recent", "user-b", now.Add(-23*time.Hour)),
	} {
		require.NoError(t, sessionEvents.Append(ctx, e))
	}

	for _, e := range []*domain.PATEvent{
		testPATEvent("pe-old-1", "p1", longAgo),
		testPATEvent("pe-old-2", "p2", now.Add(-30*time.Hour)),
		testPATEvent("pe-new-1", "p1", now.Add(-time.Hour)),
		testPATEvent("pe-new-2", "p2", now),
	} {
		require.NoError(t, patEvents.Append(ctx, e))
	}

	got, err := svc.Purge(ctx, authretention.PurgeInput{
		Now:            now,
		SessionGrace:   time.Hour,
		EventRetention: 24 * time.Hour,
		Batch:          2, // fewer than the rows of any bucket: forces several batches
	})
	require.NoError(t, err)
	assert.Equal(t, authretention.PurgeResult{Sessions: 2, SessionEvents: 3, PATEvents: 2}, got)

	// Primary buckets keep only the live and recent rows.
	assert.Equal(t, []string{"s-expired-recent", "s-live"}, bucketKeys(t, pkgManager, "sessions"))
	assert.Equal(t, []string{"ev-new-1", "ev-new-2"}, bucketKeys(t, pkgManager, "session_events"))
	assert.Equal(t, []string{"pe-new-1", "pe-new-2"}, bucketKeys(t, pkgManager, "pat_events"))

	// No orphan index entries remain.
	assert.Equal(t,
		[]string{"user-a\x00s-live", "user-b\x00s-expired-recent"},
		bucketKeys(t, pkgManager, "sessions_by_user"))
	assert.Equal(t,
		[]string{"s-expired-recent\x00ev-new-2", "s-live\x00ev-new-1"},
		bucketKeys(t, pkgManager, "session_events_by_session"))
	assert.Equal(t,
		[]string{"user-a\x00ev-new-1", "user-b\x00ev-new-2"},
		bucketKeys(t, pkgManager, "session_events_by_user"))
	assert.Equal(t,
		[]string{"p1\x00pe-new-1", "p2\x00pe-new-2"},
		bucketKeys(t, pkgManager, "pat_events_by_pat"))

	// The list reads agree.
	assert.Equal(t, []string{"s-live"}, sessionIDs(t, sessions, "user-a"))
	assert.Equal(t, []string{"s-expired-recent"}, sessionIDs(t, sessions, "user-b"))

	byUser, err := sessionEvents.ListByUser(ctx, "user-a", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"ev-new-1"}, eventIDs(byUser))

	byUser, err = sessionEvents.ListByUser(ctx, "user-b", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"ev-new-2"}, eventIDs(byUser))

	for sessionID, want := range map[string][]string{
		"s-live":           {"ev-new-1"},
		"s-expired-recent": {"ev-new-2"},
		"s-expired-old":    {},
		"s-revoked-old":    {},
	} {
		bySession, err := sessionEvents.ListBySession(ctx, sessionID)
		require.NoError(t, err)
		assert.Equal(t, want, eventIDs(bySession), "events of %s", sessionID)
	}

	for patID, want := range map[string][]string{"p1": {"pe-new-1"}, "p2": {"pe-new-2"}} {
		byPAT, err := patEvents.ListByPAT(ctx, patID)
		require.NoError(t, err)

		ids := make([]string, 0, len(byPAT))
		for _, e := range byPAT {
			ids = append(ids, e.ID)
		}

		assert.Equal(t, want, ids, "events of %s", patID)
	}

	// A second pass finds nothing left to delete.
	again, err := svc.Purge(ctx, authretention.PurgeInput{
		Now:            now,
		SessionGrace:   time.Hour,
		EventRetention: 24 * time.Hour,
		Batch:          2,
	})
	require.NoError(t, err)
	assert.Equal(t, authretention.PurgeResult{}, again)
}

func testSession(id, userID string, expiresAt time.Time, revokedAt *time.Time) *domain.Session {
	created := expiresAt.Add(-72 * time.Hour)

	return &domain.Session{
		ID:         id,
		UserID:     userID,
		ClientType: domain.ClientTypeWeb,
		IP:         "127.0.0.1",
		UserAgent:  "test-agent",
		CreatedAt:  created,
		LastSeenAt: created,
		ExpiresAt:  expiresAt,
		RevokedAt:  revokedAt,
	}
}

func testSessionEvent(id, sessionID, userID string, ts time.Time) *domain.SessionEvent {
	return &domain.SessionEvent{
		ID:        id,
		SessionID: sessionID,
		UserID:    userID,
		Type:      domain.SessionEventCreated,
		IP:        "127.0.0.1",
		UserAgent: "test-agent",
		Timestamp: ts,
	}
}

func testPATEvent(id, patID string, ts time.Time) *domain.PATEvent {
	return &domain.PATEvent{
		ID:        id,
		PATID:     patID,
		UserID:    "user-a",
		Type:      domain.PATEventUsed,
		ActorID:   "user-a",
		IP:        "10.0.0.1",
		Timestamp: ts,
	}
}

func sessionIDs(t *testing.T, repo *sessionrepo.Repository, userID string) []string {
	t.Helper()

	list, err := repo.ListByUser(t.Context(), userID)
	require.NoError(t, err)

	ids := make([]string, 0, len(list))
	for _, s := range list {
		ids = append(ids, s.ID)
	}

	return ids
}

func eventIDs(events []*domain.SessionEvent) []string {
	ids := make([]string, 0, len(events))
	for _, e := range events {
		ids = append(ids, e.ID)
	}

	return ids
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
