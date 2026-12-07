package pat_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	patrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/pat"
)

func newPATEvent(id, patID string, typ domain.PATEventType, offset time.Duration) *domain.PATEvent {
	return &domain.PATEvent{
		ID:        id,
		PATID:     patID,
		UserID:    "u1",
		Type:      typ,
		ActorID:   "actor-1",
		Reason:    "reason",
		IP:        "10.0.0.1",
		Timestamp: testNow.Add(offset),
	}
}

func TestEventRepository_Append(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		event   *domain.PATEvent
		wantErr string
	}{
		{
			name:  "valid event is stored with every field",
			event: newPATEvent("e1", "p1", domain.PATEventRevokedByAdmin, 0),
		},
		{
			name: "invalid event is rejected",
			event: func() *domain.PATEvent {
				e := newPATEvent("e1", "p1", domain.PATEventCreated, 0)
				e.PATID = ""

				return e
			}(),
			wantErr: "append pat event: validation: patId: pat_id is required",
		},
		{
			name: "event without type is rejected",
			event: func() *domain.PATEvent {
				e := newPATEvent("e1", "p1", "", 0)

				return e
			}(),
			wantErr: "append pat event: validation: type: type is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := patrepo.NewEventRepository(newManager(t))

			err := repo.Append(t.Context(), tt.event)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)

			got, err := repo.ListByPAT(t.Context(), tt.event.PATID)
			require.NoError(t, err)
			assert.Equal(t, []*domain.PATEvent{tt.event}, got)
		})
	}
}

func TestEventRepository_ListByPAT(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		patID   string
		inTx    bool // list inside a read transaction instead of auto-tx
		wantIDs []string
	}{
		{
			name:    "events of the pat oldest first, equal times by id",
			patID:   "p1",
			wantIDs: []string{"e3", "e2", "e1", "e6"},
		},
		{
			name:    "events of the pat inside a read transaction",
			patID:   "p1",
			inTx:    true,
			wantIDs: []string{"e3", "e2", "e1", "e6"},
		},
		{name: "pat whose id shares a prefix is not mixed in", patID: "p10", wantIDs: []string{"e4"}},
		{
			name:    "pat sorting between others, inside a read transaction",
			patID:   "p10",
			inTx:    true,
			wantIDs: []string{"e4"},
		},
		{name: "pat without events", patID: "p2", wantIDs: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := newManager(t)
			repo := patrepo.NewEventRepository(mgr)
			// IDs run against time, so key order and time order differ.
			for _, e := range []*domain.PATEvent{
				newPATEvent("e6", "p1", domain.PATEventUsed, 2*time.Minute),
				newPATEvent("e2", "p1", domain.PATEventUsed, time.Minute),
				newPATEvent("e3", "p1", domain.PATEventCreated, 0),
				newPATEvent("e1", "p1", domain.PATEventRevokedByUser, 2*time.Minute),
				newPATEvent("e4", "p10", domain.PATEventCreated, 0),
				newPATEvent("e5", "p3", domain.PATEventCreated, 0),
			} {
				require.NoError(t, repo.Append(t.Context(), e))
			}

			var (
				got []*domain.PATEvent
				err error
			)

			if tt.inTx {
				require.NoError(t, mgr.WithReadTx(t.Context(), func(ctx context.Context) error {
					got, err = repo.ListByPAT(ctx, tt.patID)

					return nil
				}))
			} else {
				got, err = repo.ListByPAT(t.Context(), tt.patID)
			}

			require.NoError(t, err)

			ids := make([]string, 0, len(got))
			for _, e := range got {
				assert.Equal(t, tt.patID, e.PATID)
				ids = append(ids, e.ID)
			}

			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}
