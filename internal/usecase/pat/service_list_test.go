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
				m.pats.EXPECT().ListByUser(gomock.Any(), ownerID).
					Return([]*domain.PAT{{ID: "p2", UserID: ownerID}, {ID: "p1", UserID: ownerID}}, nil)
			},
			want: []*domain.PAT{{ID: "p2", UserID: ownerID}, {ID: "p1", UserID: ownerID}},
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
				m.pats.EXPECT().ListByUser(gomock.Any(), ownerID).Return(nil, errors.New("db down"))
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
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.pats.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.PAT{{ID: "p1"}}, nil)
			},
			want: []*domain.PAT{{ID: "p1"}},
		},
		{
			name:   "admin with manage-user rights lists another user's pats",
			actor:  admin,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)
				m.pats.EXPECT().ListByUser(gomock.Any(), ownerID).Return([]*domain.PAT{{ID: "p1"}}, nil)
			},
			want: []*domain.PAT{{ID: "p1"}},
		},
		{
			name:   "actor without rights is denied",
			actor:  admin,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(domain.ErrForbidden)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "list user pats: manage user pats: forbidden",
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
			wantErr: "list user pats: manage user pats: permission escalation",
		},
		{
			name:   "unauthenticated",
			actor:  anon,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
			},
			errIs:   domain.ErrUnauthorized,
			wantErr: "list user pats: unauthorized",
		},
		{
			name:   "empty user id",
			actor:  admin,
			userID: "",
			mockFunc: func(m mocks) {
				m.passReadTx(1)
			},
			wantErr: "list user pats: validation: userId: user_id is required",
		},
		{
			name:   "service failure",
			actor:  owner,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.pats.EXPECT().ListByUser(gomock.Any(), ownerID).Return(nil, errors.New("db down"))
			},
			wantErr: "list user pats: db down",
		},
		{
			name:   "transaction failure",
			actor:  owner,
			userID: ownerID,
			mockFunc: func(m mocks) {
				m.txm.EXPECT().WithReadTx(gomock.Any(), gomock.Any()).Return(errors.New("begin failed"))
			},
			wantErr: "list user pats: begin failed",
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
