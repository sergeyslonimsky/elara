package pat_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestService_ListMine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     []*domain.PAT
	}{
		{
			name:  "lists the caller's own pats",
			actor: owner,
			mockFunc: func(m mocks) {
				m.pats.EXPECT().ListByUser(gomock.Any(), "owner").
					Return([]*domain.PAT{{ID: "p2", UserID: "owner"}, {ID: "p1", UserID: "owner"}}, nil)
			},
			want: []*domain.PAT{{ID: "p2", UserID: "owner"}, {ID: "p1", UserID: "owner"}},
		},
		{
			name:     "unauthenticated",
			actor:    anon,
			mockFunc: func(mocks) {},
			errIs:    domain.ErrUnauthorized,
		},
		{
			name:  "service failure",
			actor: owner,
			mockFunc: func(m mocks) {
				m.pats.EXPECT().ListByUser(gomock.Any(), "owner").Return(nil, errors.New("db down"))
			},
			wantErr: "list own pats: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().ListMine(t.Context(), tt.actor)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_ListForUser(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		userID   string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     []*domain.PAT
	}{
		{
			name:   "owner lists own pats without a scope check",
			actor:  owner,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.pats.EXPECT().ListByUser(gomock.Any(), "owner").Return([]*domain.PAT{{ID: "p1"}}, nil)
			},
			want: []*domain.PAT{{ID: "p1"}},
		},
		{
			name:   "admin with manage-user rights lists another user's pats",
			actor:  admin,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.scope.EXPECT().RequireManageUser(gomock.Any(), "admin", "owner").Return(nil)
				m.pats.EXPECT().ListByUser(gomock.Any(), "owner").Return([]*domain.PAT{{ID: "p1"}}, nil)
			},
			want: []*domain.PAT{{ID: "p1"}},
		},
		{
			name:   "actor without rights is denied",
			actor:  admin,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.scope.EXPECT().RequireManageUser(gomock.Any(), "admin", "owner").Return(domain.ErrForbidden)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "manage user pats: forbidden",
		},
		{
			name:   "anti-escalation denies",
			actor:  admin,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.scope.EXPECT().RequireManageUser(gomock.Any(), "admin", "owner").
					Return(domain.ErrPermissionEscalation)
			},
			errIs:   domain.ErrPermissionEscalation,
			wantErr: "manage user pats: permission escalation",
		},
		{
			name:     "unauthenticated",
			actor:    anon,
			userID:   "owner",
			mockFunc: func(mocks) {},
			errIs:    domain.ErrUnauthorized,
			wantErr:  "unauthorized",
		},
		{
			name:     "empty user id",
			actor:    admin,
			userID:   "",
			mockFunc: func(mocks) {},
			wantErr:  "validation: userId: user_id is required",
		},
		{
			name:   "service failure",
			actor:  owner,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.pats.EXPECT().ListByUser(gomock.Any(), "owner").Return(nil, errors.New("db down"))
			},
			wantErr: "list user pats: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().ListForUser(t.Context(), tt.actor, tt.userID)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.EqualError(t, err, tt.wantErr)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
