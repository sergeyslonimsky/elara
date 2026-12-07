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

func TestService_Validate(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	revokedAt := now.Add(-time.Minute)

	const raw = "elp_secret"

	hash := domain.HashPATSecret(raw)

	tests := []struct {
		name     string
		raw      string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     *domain.PAT
	}{
		{
			name: "active pat",
			raw:  raw,
			mockFunc: func(m mocks) {
				m.repo.EXPECT().GetByHash(gomock.Any(), hash).
					Return(&domain.PAT{ID: "p1", UserID: "u1", ExpiresAt: now.Add(time.Hour)}, nil)
				m.clock.EXPECT().Now().Return(now)
			},
			want: &domain.PAT{ID: "p1", UserID: "u1", ExpiresAt: now.Add(time.Hour)},
		},
		{
			name:     "not a pat secret (service token shape) is refused without lookup",
			raw:      "elr_secret",
			mockFunc: func(mocks) {},
			errIs:    domain.ErrInvalidCredential,
			wantErr:  "pats: validate: not a pat secret",
		},
		{
			name: "unknown secret",
			raw:  raw,
			mockFunc: func(m mocks) {
				m.repo.EXPECT().GetByHash(gomock.Any(), hash).
					Return(nil, storage.ErrResourceNotFound)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "pats: validate: unknown pat",
		},
		{
			name: "revoked pat",
			raw:  raw,
			mockFunc: func(m mocks) {
				m.repo.EXPECT().GetByHash(gomock.Any(), hash).
					Return(&domain.PAT{ID: "p1", ExpiresAt: now.Add(time.Hour), RevokedAt: &revokedAt}, nil)
				m.clock.EXPECT().Now().Return(now)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "pats: validate p1: personal access token revoked",
		},
		{
			name: "expired pat",
			raw:  raw,
			mockFunc: func(m mocks) {
				m.repo.EXPECT().GetByHash(gomock.Any(), hash).
					Return(&domain.PAT{ID: "p1", ExpiresAt: now}, nil)
				m.clock.EXPECT().Now().Return(now)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "pats: validate p1: personal access token expired",
		},
		{
			name: "repository failure is not an invalid credential",
			raw:  raw,
			mockFunc: func(m mocks) {
				m.repo.EXPECT().GetByHash(gomock.Any(), hash).Return(nil, errors.New("db down"))
			},
			wantErr: "pats: validate: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().Validate(t.Context(), tt.raw)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, got)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				require.NotErrorIs(t, err, domain.ErrInvalidCredential)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
