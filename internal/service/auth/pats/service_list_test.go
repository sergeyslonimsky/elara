package pats_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

func TestService_Get(t *testing.T) {
	t.Parallel()

	revokedAt := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		mockFunc func(m mocks)
		errIs    error
		want     *domain.PAT
	}{
		{
			name: "revoked pat is still returned",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(&domain.PAT{ID: "p1", RevokedAt: &revokedAt}, nil)
			},
			want: &domain.PAT{ID: "p1", RevokedAt: &revokedAt},
		},
		{
			name: "unknown pat",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().Get(gomock.Any(), "p1").Return(nil, storage.ErrResourceNotFound)
			},
			errIs: storage.ErrResourceNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().Get(t.Context(), "p1")

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, "pats: get: ")

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_ListByUser(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	revokedAt := base.Add(time.Hour)

	tests := []struct {
		name     string
		mockFunc func(m mocks)
		wantErr  string
		wantIDs  []string
	}{
		{
			name: "revoked excluded, expired kept, newest first",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().ListByUser(gomock.Any(), "u1").Return([]*domain.PAT{
					{ID: "old", CreatedAt: base, ExpiresAt: base.Add(time.Minute)}, // expired: still listed
					{ID: "revoked", CreatedAt: base.Add(3 * time.Hour), RevokedAt: &revokedAt},
					{ID: "new", CreatedAt: base.Add(2 * time.Hour)},
					{ID: "mid", CreatedAt: base.Add(time.Hour)},
				}, nil)
			},
			wantIDs: []string{"new", "mid", "old"},
		},
		{
			name: "no pats",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().ListByUser(gomock.Any(), "u1").Return([]*domain.PAT{}, nil)
			},
			wantIDs: []string{},
		},
		{
			name: "repository failure",
			mockFunc: func(m mocks) {
				m.repo.EXPECT().ListByUser(gomock.Any(), "u1").Return(nil, errors.New("db down"))
			},
			wantErr: "pats: list: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().ListByUser(t.Context(), "u1")

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)

			ids := make([]string, 0, len(got))
			for _, p := range got {
				ids = append(ids, p.ID)
			}

			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}
