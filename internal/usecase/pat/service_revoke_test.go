package pat_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

func TestService_RevokeMine(t *testing.T) {
	t.Parallel()

	byOwner := pats.RevokeParams{ActorID: "owner", Reason: "revoked by owner", Type: domain.PATEventRevokedByUser}

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
	}{
		{
			name:  "owner revokes own pat as revoked_by_user",
			actor: owner,
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(&domain.PAT{ID: "p1", UserID: "owner"}, nil)
				m.pats.EXPECT().Revoke(gomock.Any(), "p1", byOwner).Return(nil)
			},
		},
		{
			name:  "another user's pat answers not found and is not revoked",
			actor: owner,
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(&domain.PAT{ID: "p1", UserID: "someone-else"}, nil)
			},
			errIs:   domain.ErrNotFound,
			wantErr: "revoke own pat: not found",
		},
		{
			name:  "missing pat answers not found",
			actor: owner,
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(nil, storage.ErrResourceNotFound)
			},
			errIs:   domain.ErrNotFound,
			wantErr: "revoke own pat: not found",
		},
		{
			name:     "unauthenticated",
			actor:    anon,
			mockFunc: func(mocks) {},
			errIs:    domain.ErrUnauthorized,
			wantErr:  "unauthorized",
		},
		{
			name:  "get failure",
			actor: owner,
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(nil, errors.New("db down"))
			},
			wantErr: "revoke own pat: get pat: db down",
		},
		{
			name:  "revoke failure",
			actor: owner,
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(&domain.PAT{ID: "p1", UserID: "owner"}, nil)
				m.pats.EXPECT().Revoke(gomock.Any(), "p1", byOwner).Return(errors.New("db down"))
			},
			wantErr: "revoke own pat: revoke pat: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().RevokeMine(t.Context(), tt.actor, "p1")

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

func TestService_RevokeForUser(t *testing.T) {
	t.Parallel()

	byAdmin := pats.RevokeParams{ActorID: "admin", Reason: "revoked by admin", Type: domain.PATEventRevokedByAdmin}
	byOwner := pats.RevokeParams{ActorID: "owner", Reason: "revoked by owner", Type: domain.PATEventRevokedByUser}

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		userID   string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
	}{
		{
			name:   "admin with manage-user rights revokes as revoked_by_admin",
			actor:  admin,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.passTx(2)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), "admin", "owner").Return(nil)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(&domain.PAT{ID: "p1", UserID: "owner"}, nil)
				m.pats.EXPECT().Revoke(gomock.Any(), "p1", byAdmin).Return(nil)
			},
		},
		{
			name:   "owner through the admin path revokes as revoked_by_user without a scope check",
			actor:  owner,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.passTx(2)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(&domain.PAT{ID: "p1", UserID: "owner"}, nil)
				m.pats.EXPECT().Revoke(gomock.Any(), "p1", byOwner).Return(nil)
			},
		},
		{
			name:   "actor without rights is denied before any lookup",
			actor:  admin,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), "admin", "owner").Return(domain.ErrForbidden)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "revoke user pat: manage user pats: forbidden",
		},
		{
			name:   "anti-escalation denies",
			actor:  admin,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), "admin", "owner").
					Return(domain.ErrPermissionEscalation)
			},
			errIs:   domain.ErrPermissionEscalation,
			wantErr: "revoke user pat: manage user pats: permission escalation",
		},
		{
			name:   "pat of a different user than userID answers not found",
			actor:  admin,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.passTx(2)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), "admin", "owner").Return(nil)
				m.pats.EXPECT().Get(gomock.Any(), "p1").Return(&domain.PAT{ID: "p1", UserID: "victim"}, nil)
			},
			errIs:   domain.ErrNotFound,
			wantErr: "revoke user pat: not found",
		},
		{
			name:   "unauthenticated",
			actor:  anon,
			userID: "owner",
			mockFunc: func(m mocks) {
				m.passTx(1)
			},
			errIs:   domain.ErrUnauthorized,
			wantErr: "revoke user pat: unauthorized",
		},
		{
			name:   "empty user id",
			actor:  admin,
			userID: "",
			mockFunc: func(m mocks) {
				m.passTx(1)
			},
			wantErr: "revoke user pat: validation: userId: user_id is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().RevokeForUser(t.Context(), tt.actor, tt.userID, "p1")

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
