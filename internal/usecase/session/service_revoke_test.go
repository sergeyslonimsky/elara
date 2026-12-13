package session_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/session"
)

func TestService_RevokeMine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		handle   string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
	}{
		{
			name:   "revokes the session with the handle as revoked_by_user",
			actor:  owner,
			handle: domain.SessionHandle("s2"),
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
					{ID: "s2", UserID: ownerID},
				}, nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s2", ownerID, "revoked by owner", domain.SessionEventRevokedByUser).
					Return(nil)
			},
		},
		{
			name:   "raw session id is not accepted as a handle",
			actor:  owner,
			handle: "s1",
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
				}, nil)
			},
			errIs:   domain.ErrNotFound,
			wantErr: "revoke own session: not found",
		},
		{
			name:   "unknown handle answers not found",
			actor:  owner,
			handle: domain.SessionHandle("someone-else"),
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
				}, nil)
			},
			errIs:   domain.ErrNotFound,
			wantErr: "revoke own session: not found",
		},
		{
			name:     "unauthenticated",
			actor:    anon,
			handle:   domain.SessionHandle("s1"),
			mockFunc: func(mocks) {},
			errIs:    domain.ErrUnauthorized,
			wantErr:  "unauthorized",
		},
		{
			name:   "list failure",
			actor:  owner,
			handle: domain.SessionHandle("s1"),
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return(nil, errors.New("db down"))
			},
			wantErr: "revoke own session: list sessions: db down",
		},
		{
			name:   "revoke failure",
			actor:  owner,
			handle: domain.SessionHandle("s1"),
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
				}, nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s1", ownerID, "revoked by owner", domain.SessionEventRevokedByUser).
					Return(errors.New("db down"))
			},
			wantErr: "revoke own session: revoke session: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().RevokeMine(t.Context(), tt.actor, tt.handle)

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
		})
	}
}

func TestService_RevokeMyOthers(t *testing.T) {
	t.Parallel()

	const reason = "other sessions revoked by owner"

	tests := []struct {
		name      string
		actor     domain.AuthInfo
		currentID string
		mockFunc  func(m mocks)
		errIs     error
		wantErr   string
		want      int
	}{
		{
			name:      "revokes every active session but the current one",
			actor:     owner,
			currentID: "cur",
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListMine(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
					{ID: "cur", UserID: ownerID},
					{ID: "s2", UserID: ownerID},
				}, nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s1", ownerID, reason, domain.SessionEventRevokedByUser).Return(nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s2", ownerID, reason, domain.SessionEventRevokedByUser).Return(nil)
			},
			want: 2,
		},
		{
			name:      "only the current session revokes nothing",
			actor:     owner,
			currentID: "cur",
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListMine(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "cur", UserID: ownerID},
				}, nil)
			},
			want: 0,
		},
		{
			name:      "unauthenticated",
			actor:     anon,
			currentID: "cur",
			mockFunc:  func(mocks) {},
			errIs:     domain.ErrUnauthorized,
			wantErr:   "unauthorized",
		},
		{
			name:      "no current session",
			actor:     owner,
			currentID: "",
			mockFunc:  func(mocks) {},
			errIs:     domain.ErrUnauthorized,
			wantErr:   "unauthorized",
		},
		{
			name:      "list failure",
			actor:     owner,
			currentID: "cur",
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListMine(gomock.Any(), ownerID).Return(nil, errors.New("db down"))
			},
			wantErr: "revoke other own sessions: list active sessions: db down",
		},
		{
			name:      "revoke failure aborts",
			actor:     owner,
			currentID: "cur",
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListMine(gomock.Any(), ownerID).Return([]*domain.Session{
					{ID: "s1", UserID: ownerID},
					{ID: "s2", UserID: ownerID},
				}, nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s1", ownerID, reason, domain.SessionEventRevokedByUser).
					Return(errors.New("db down"))
			},
			wantErr: "revoke other own sessions: revoke session: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().RevokeMyOthers(t.Context(), tt.actor, tt.currentID)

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

func TestService_Terminate(t *testing.T) {
	t.Parallel()

	handle := domain.SessionHandle("s1")
	ownerSessions := []*domain.Session{
		{ID: "s0", UserID: ownerID},
		{ID: "s1", UserID: ownerID},
	}

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		in       session.TerminateInput
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
	}{
		{
			name:  "admin terminates after authorization, as revoked_by_admin with the reason",
			actor: admin,
			in:    session.TerminateInput{UserID: ownerID, Handle: handle, Reason: "suspicious login"},
			mockFunc: func(m mocks) {
				m.passTx(1)
				gomock.InOrder(
					m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil),
					m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return(ownerSessions, nil),
					m.sessions.EXPECT().
						Revoke(gomock.Any(), "s1", adminID, "suspicious login", domain.SessionEventRevokedByAdmin).
						Return(nil),
				)
			},
		},
		{
			name:  "empty reason falls back to the generic one",
			actor: admin,
			in:    session.TerminateInput{UserID: ownerID, Handle: handle},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return(ownerSessions, nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s1", adminID, "terminated by admin", domain.SessionEventRevokedByAdmin).
					Return(nil)
			},
		},
		{
			name:  "owner terminating own session is revoked_by_user without a scope check",
			actor: owner,
			in:    session.TerminateInput{UserID: ownerID, Handle: handle, Reason: "lost laptop"},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return(ownerSessions, nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s1", ownerID, "lost laptop", domain.SessionEventRevokedByUser).
					Return(nil)
			},
		},
		{
			name:  "actor without rights is denied before any lookup",
			actor: admin,
			in:    session.TerminateInput{UserID: ownerID, Handle: handle},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(domain.ErrForbidden)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "terminate session: manage user sessions: forbidden",
		},
		{
			name:  "anti-escalation denies before any lookup",
			actor: admin,
			in:    session.TerminateInput{UserID: ownerID, Handle: handle},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).
					Return(domain.ErrPermissionEscalation)
			},
			errIs:   domain.ErrPermissionEscalation,
			wantErr: "terminate session: manage user sessions: permission escalation",
		},
		{
			name:  "unknown handle answers not found",
			actor: admin,
			in:    session.TerminateInput{UserID: ownerID, Handle: domain.SessionHandle("other-user-session")},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return(ownerSessions, nil)
			},
			errIs:   domain.ErrNotFound,
			wantErr: "terminate session: not found",
		},
		{
			name:  "unauthenticated",
			actor: anon,
			in:    session.TerminateInput{UserID: ownerID, Handle: handle},
			mockFunc: func(m mocks) {
				m.passTx(1)
			},
			errIs:   domain.ErrUnauthorized,
			wantErr: "terminate session: unauthorized",
		},
		{
			name:  "empty user id",
			actor: admin,
			in:    session.TerminateInput{Handle: handle},
			mockFunc: func(m mocks) {
				m.passTx(1)
			},
			wantErr: "terminate session: validation: userId: user_id is required",
		},
		{
			name:  "revoke failure",
			actor: admin,
			in:    session.TerminateInput{UserID: ownerID, Handle: handle},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)
				m.sessions.EXPECT().ListByUser(gomock.Any(), ownerID).Return(ownerSessions, nil)
				m.sessions.EXPECT().
					Revoke(gomock.Any(), "s1", adminID, "terminated by admin", domain.SessionEventRevokedByAdmin).
					Return(errors.New("db down"))
			},
			wantErr: "terminate session: revoke session: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().Terminate(t.Context(), tt.actor, tt.in)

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
		})
	}
}
