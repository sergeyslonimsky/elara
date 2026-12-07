package pats_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

func TestService_MarkUsed(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	justUnderThrottle := now.Add(-59 * time.Second)
	atThrottle := now.Add(-60 * time.Second)
	revokedAt := now.Add(-time.Minute)
	errDB := errors.New("db down")

	active := func(lastUsed *time.Time) *domain.PAT {
		return &domain.PAT{
			ID:         "p1",
			UserID:     "u1",
			ExpiresAt:  now.Add(time.Hour),
			LastUsedAt: lastUsed,
			LastUsedIP: "10.0.0.1",
		}
	}

	used := func() *domain.PAT {
		p := active(&now)
		p.LastUsedIP = "10.0.0.2"

		return p
	}

	tests := []struct {
		name     string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
	}{
		{
			name: "first use sets last-used fields and records a used event",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(nil), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), used()).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), eventMatcher(domain.PATEvent{
					PATID:     "p1",
					UserID:    "u1",
					Type:      domain.PATEventUsed,
					ActorID:   "u1",
					IP:        "10.0.0.2",
					Timestamp: now,
				})).Return(nil)
			},
		},
		{
			name: "use within the throttle window writes nothing",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(&justUnderThrottle), nil)
				m.clock.EXPECT().Now().Return(now)
			},
		},
		{
			name: "use once the throttle window passed writes again",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(&atThrottle), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), used()).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), gomock.AssignableToTypeOf(&domain.PATEvent{})).Return(nil)
			},
		},
		{
			name: "revoked pat is a silent no-op",
			mockFunc: func(m mocks) {
				p := active(nil)
				p.RevokedAt = &revokedAt
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(p, nil)
				m.clock.EXPECT().Now().Return(now)
			},
		},
		{
			name: "expired pat is a silent no-op",
			mockFunc: func(m mocks) {
				p := active(nil)
				p.ExpiresAt = now
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(p, nil)
				m.clock.EXPECT().Now().Return(now)
			},
		},
		{
			name: "unknown pat",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(nil, storage.ErrResourceNotFound)
			},
			errIs: storage.ErrResourceNotFound,
		},
		{
			name: "update failure",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(nil), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), used()).Return(errDB)
			},
			wantErr: "pats: mark used: db down",
		},
		{
			name: "event failure",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(nil), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), used()).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), gomock.AssignableToTypeOf(&domain.PATEvent{})).Return(errDB)
			},
			wantErr: "pats: mark used: append used event: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().MarkUsed(t.Context(), "p1", "10.0.0.2")

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
