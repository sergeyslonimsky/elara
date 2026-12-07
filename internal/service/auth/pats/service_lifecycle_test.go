package pats_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	patrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/pat"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

type realStack struct {
	svc    *pats.Service
	events *patrepo.EventRepository
}

func newRealStack(t *testing.T) realStack {
	t.Helper()

	store, err := bbolt.Open(filepath.Join(t.TempDir(), "elara.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	mgr := pkgbbolt.NewManager(store.DB())
	events := patrepo.NewEventRepository(mgr)

	return realStack{
		svc:    pats.New(patrepo.NewRepository(mgr), events, pats.RealClock{}, testLimits),
		events: events,
	}
}

// eventTypes returns the types of patID's events. Event IDs are random, so
// the Repository returns them in no particular order: compare as a set.
func eventTypes(t *testing.T, s realStack, patID string) []domain.PATEventType {
	t.Helper()

	evs, err := s.events.ListByPAT(t.Context(), patID)
	require.NoError(t, err)

	out := make([]domain.PATEventType, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.Type)
	}

	return out
}

// TestService_Lifecycle drives the service over real bbolt repositories: the
// secret is returned once, several PATs coexist, and revoking one makes only
// that one fail validation.
func TestService_Lifecycle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  func(t *testing.T, s realStack)
	}{
		{
			name: "secret validates, is never stored and is not listed",
			run: func(t *testing.T, s realStack) {
				t.Helper()

				before := time.Now()
				pat, raw, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u1", Name: "laptop"})
				require.NoError(t, err)
				assert.WithinRange(
					t,
					pat.ExpiresAt,
					before.Add(testLimits.DefaultTTL),
					time.Now().Add(testLimits.DefaultTTL),
				)

				got, err := s.svc.Validate(t.Context(), raw)
				require.NoError(t, err)
				assert.Equal(t, pat.ID, got.ID)

				list, err := s.svc.ListByUser(t.Context(), "u1")
				require.NoError(t, err)
				require.Len(t, list, 1)
				assert.NotEqual(t, raw, list[0].SecretHash)
				assert.NotContains(t, list[0].SecretHash, domain.PATSecretPrefix)

				assert.Equal(t, []domain.PATEventType{domain.PATEventCreated}, eventTypes(t, s, pat.ID))
			},
		},
		{
			name: "several pats per user; revoking one leaves the others working",
			run: func(t *testing.T, s realStack) {
				t.Helper()

				p1, raw1, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u1", Name: "one"})
				require.NoError(t, err)
				_, raw2, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u1", Name: "two"})
				require.NoError(t, err)
				p3, raw3, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u1", Name: "three"})
				require.NoError(t, err)

				// Issuing later PATs did not disturb the first one.
				_, err = s.svc.Validate(t.Context(), raw1)
				require.NoError(t, err)

				require.NoError(t, s.svc.Revoke(t.Context(), p3.ID, pats.RevokeParams{
					ActorID: "u1",
					Type:    domain.PATEventRevokedByUser,
				}))

				_, err = s.svc.Validate(t.Context(), raw3)
				require.ErrorIs(t, err, domain.ErrPATRevoked)
				require.ErrorIs(t, err, domain.ErrInvalidCredential)

				for _, raw := range []string{raw1, raw2} {
					_, err = s.svc.Validate(t.Context(), raw)
					require.NoError(t, err)
				}

				list, err := s.svc.ListByUser(t.Context(), "u1")
				require.NoError(t, err)
				assert.Len(t, list, 2)

				// Revoking again is a no-op without a second event.
				require.NoError(t, s.svc.Revoke(t.Context(), p3.ID, pats.RevokeParams{
					ActorID: "admin",
					Type:    domain.PATEventRevokedByAdmin,
				}))
				assert.ElementsMatch(t,
					[]domain.PATEventType{domain.PATEventCreated, domain.PATEventRevokedByUser},
					eventTypes(t, s, p3.ID))

				stored, err := s.svc.Get(t.Context(), p3.ID)
				require.NoError(t, err)
				assert.Equal(t, "u1", stored.RevokedBy)

				assert.Equal(t, []domain.PATEventType{domain.PATEventCreated}, eventTypes(t, s, p1.ID))
			},
		},
		{
			name: "revoke all for user cascades only to that user's pats",
			run: func(t *testing.T, s realStack) {
				t.Helper()

				a, rawA, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u1", Name: "a"})
				require.NoError(t, err)
				_, rawOther, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u2", Name: "other"})
				require.NoError(t, err)

				require.NoError(t, s.svc.RevokeAllForUser(t.Context(), "u1", "admin", "deactivated"))

				_, err = s.svc.Validate(t.Context(), rawA)
				require.ErrorIs(t, err, domain.ErrPATRevoked)

				_, err = s.svc.Validate(t.Context(), rawOther)
				require.NoError(t, err)

				assert.ElementsMatch(t,
					[]domain.PATEventType{domain.PATEventCreated, domain.PATEventRevokedCascade},
					eventTypes(t, s, a.ID))
			},
		},
		{
			name: "mark used is throttled to one event",
			run: func(t *testing.T, s realStack) {
				t.Helper()

				p, _, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u1", Name: "a"})
				require.NoError(t, err)

				require.NoError(t, s.svc.MarkUsed(t.Context(), p.ID, "10.0.0.9"))
				require.NoError(t, s.svc.MarkUsed(t.Context(), p.ID, "10.0.0.10"))

				stored, err := s.svc.Get(t.Context(), p.ID)
				require.NoError(t, err)
				require.NotNil(t, stored.LastUsedAt)
				assert.Equal(t, "10.0.0.9", stored.LastUsedIP)
				assert.ElementsMatch(t,
					[]domain.PATEventType{domain.PATEventCreated, domain.PATEventUsed},
					eventTypes(t, s, p.ID))
			},
		},
		{
			name: "blank name is rejected before anything is stored",
			run: func(t *testing.T, s realStack) {
				t.Helper()

				_, _, err := s.svc.Issue(t.Context(), pats.IssueParams{UserID: "u1", Name: "   "})
				require.ErrorContains(t, err, "pats: issue: validation: name: name is required")

				list, err := s.svc.ListByUser(t.Context(), "u1")
				require.NoError(t, err)
				assert.Empty(t, list)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tt.run(t, newRealStack(t))
		})
	}
}
