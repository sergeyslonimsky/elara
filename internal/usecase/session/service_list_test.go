package session_test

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
		want     []*domain.Session
	}{
		{
			name:  "returns the actor's sessions",
			actor: owner,
			mockFunc: func(m mocks) {
				m.sessions.EXPECT().ListMine(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s2", UserID: ownerID},
					{ID: "s1", UserID: ownerID},
				}, nil)
			},
			want: []*domain.Session{
				{ID: "s2", UserID: ownerID},
				{ID: "s1", UserID: ownerID},
			},
		},
		{
			name:     "unauthenticated",
			actor:    anon,
			mockFunc: func(mocks) {},
			errIs:    domain.ErrUnauthorized,
			wantErr:  "unauthorized",
		},
		{
			name:  "service failure",
			actor: owner,
			mockFunc: func(m mocks) {
				m.sessions.EXPECT().ListMine(gomock.Any(), ownerID).Return(nil, errors.New("db down"))
			},
			wantErr: "list own sessions: db down",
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

func TestService_ListForUser(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		userID   string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     []*domain.Session
	}{
		{
			name:   "admin with manage-user rights lists the user's sessions",
			actor:  admin,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
				}, nil)
			},
			want: []*domain.Session{{ID: "s1", UserID: ownerID}},
		},
		{
			name:   "owner lists own sessions without a scope check",
			actor:  owner,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
				}, nil)
			},
			want: []*domain.Session{{ID: "s1", UserID: ownerID}},
		},
		{
			name:   "actor without rights is denied before any lookup",
			actor:  admin,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(domain.ErrForbidden)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "list user sessions: manage user sessions: forbidden",
		},
		{
			name:   "anti-escalation denies",
			actor:  admin,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).
					Return(domain.ErrPermissionEscalation)
			},
			errIs:   domain.ErrPermissionEscalation,
			wantErr: "list user sessions: manage user sessions: permission escalation",
		},
		{
			name:   "unauthenticated",
			actor:  anon,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
			},
			errIs:   domain.ErrUnauthorized,
			wantErr: "list user sessions: unauthorized",
		},
		{
			name:   "empty user id",
			actor:  admin,
			userID: "",
			mockFunc: func(m mocks) {
				m.passReadTx(1)
			},
			wantErr: "list user sessions: validation: userId: user_id is required",
		},
		{
			name:   "service failure",
			actor:  owner,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return(nil, errors.New("db down"))
			},
			wantErr: "list user sessions: db down",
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
