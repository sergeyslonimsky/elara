package pats_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

func TestService_Revoke(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)
	errDB := errors.New("db down")

	active := func() *domain.PAT {
		return &domain.PAT{ID: "p1", UserID: "owner", ExpiresAt: now.Add(time.Hour)}
	}

	revoked := func(at time.Time, by string) *domain.PAT {
		p := active()
		p.RevokedAt = &at
		p.RevokedBy = by

		return p
	}

	tests := []struct {
		name     string
		params   pats.RevokeParams
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
	}{
		{
			name:   "owner revoke records revoked_by_user",
			params: pats.RevokeParams{ActorID: "owner", Reason: "lost laptop", Type: domain.PATEventRevokedByUser},
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), revoked(now, "owner")).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), eventMatcher(domain.PATEvent{
					PATID:     "p1",
					UserID:    "owner",
					Type:      domain.PATEventRevokedByUser,
					ActorID:   "owner",
					Reason:    "lost laptop",
					Timestamp: now,
				})).Return(nil)
			},
		},
		{
			name:   "admin revoke records revoked_by_admin with the admin as actor",
			params: pats.RevokeParams{ActorID: "admin", Type: domain.PATEventRevokedByAdmin},
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), revoked(now, "admin")).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), eventMatcher(domain.PATEvent{
					PATID:     "p1",
					UserID:    "owner",
					Type:      domain.PATEventRevokedByAdmin,
					ActorID:   "admin",
					Timestamp: now,
				})).Return(nil)
			},
		},
		{
			name:   "already revoked pat is left alone and records nothing",
			params: pats.RevokeParams{ActorID: "admin", Type: domain.PATEventRevokedByAdmin},
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(revoked(earlier, "owner"), nil)
			},
		},
		{
			name:   "invalid event fails before the pat is written",
			params: pats.RevokeParams{ActorID: "owner"},
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(), nil)
				m.clock.EXPECT().Now().Return(now)
			},
			wantErr: "pats: revoke: build pat event: validation: type: type is required",
		},
		{
			name:   "unknown pat",
			params: pats.RevokeParams{ActorID: "owner", Type: domain.PATEventRevokedByUser},
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(nil, storage.ErrResourceNotFound)
			},
			errIs: storage.ErrResourceNotFound,
		},
		{
			name:   "update failure",
			params: pats.RevokeParams{ActorID: "owner", Type: domain.PATEventRevokedByUser},
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), revoked(now, "owner")).Return(errDB)
			},
			wantErr: "pats: revoke: update pat p1: db down",
		},
		{
			name:   "event failure",
			params: pats.RevokeParams{ActorID: "owner", Type: domain.PATEventRevokedByUser},
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(active(), nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), revoked(now, "owner")).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), gomock.AssignableToTypeOf(&domain.PATEvent{})).Return(errDB)
			},
			wantErr: "pats: revoke: append revoked_by_user event: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().Revoke(t.Context(), "p1", tt.params)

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

func TestService_RevokeAllForUser(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)
	errDB := errors.New("db down")

	pat := func(id string, revokedAt *time.Time, by string) *domain.PAT {
		return &domain.PAT{ID: id, UserID: "owner", ExpiresAt: now.Add(time.Hour), RevokedAt: revokedAt, RevokedBy: by}
	}

	cascadeEvent := func(patID string) gomock.Matcher {
		return eventMatcher(domain.PATEvent{
			PATID:     patID,
			UserID:    "owner",
			Type:      domain.PATEventRevokedCascade,
			ActorID:   "admin",
			Reason:    "user deactivated",
			Timestamp: now,
		})
	}

	tests := []struct {
		name     string
		mockFunc func(m mocks)
		wantErr  string
	}{
		{
			name: "every active pat is revoked with a cascade event; revoked ones are skipped",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().ListByUser(gomock.Any(), "owner").Return([]*domain.PAT{
					pat("p1", nil, ""),
					pat("p2", &earlier, "owner"),
					pat("p3", nil, ""),
				}, nil)
				m.clock.EXPECT().Now().Return(now).Times(2)
				gomock.InOrder(
					m.repo.EXPECT().Update(gomock.Any(), pat("p1", &now, "admin")).Return(nil),
					m.events.EXPECT().Append(gomock.Any(), cascadeEvent("p1")).Return(nil),
					m.repo.EXPECT().Update(gomock.Any(), pat("p3", &now, "admin")).Return(nil),
					m.events.EXPECT().Append(gomock.Any(), cascadeEvent("p3")).Return(nil),
				)
			},
		},
		{
			name: "user without pats",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().ListByUser(gomock.Any(), "owner").Return(nil, nil)
			},
		},
		{
			name: "list failure",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().ListByUser(gomock.Any(), "owner").Return(nil, errDB)
			},
			wantErr: "pats: revoke all: db down",
		},
		{
			name: "update failure stops the cascade",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().ListByUser(gomock.Any(), "owner").Return([]*domain.PAT{
					pat("p1", nil, ""),
					pat("p2", nil, ""),
				}, nil)
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Update(gomock.Any(), pat("p1", &now, "admin")).Return(errDB)
			},
			wantErr: "pats: revoke all: update pat p1: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().RevokeAllForUser(t.Context(), "owner", "admin", "user deactivated")

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
