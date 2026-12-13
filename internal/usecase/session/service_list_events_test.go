package session_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/usecase/session"
)

func TestService_ListEvents(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		in       session.ListEventsInput
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     *domain.Page[*domain.SessionEvent]
	}{
		{
			name:  "global log with User:Write passes the filter and defaults the limit",
			actor: admin,
			in: session.ListEventsInput{
				PageParams: domain.PageParams{Offset: 5},
				Type:       domain.SessionEventRevokedByAdmin,
				From:       from,
				To:         to,
			},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.pdp.EXPECT().HasGlobal(adminID, domain.ObjectUser, domain.ActionWrite).Return(true)
				m.sessions.EXPECT().ListEvents(gomock.Any(), sessions.EventFilter{
					Type:   domain.SessionEventRevokedByAdmin,
					From:   from,
					To:     to,
					Limit:  domain.DefaultPageLimit,
					Offset: 5,
				}).Return([]*domain.SessionEvent{{ID: "e1"}}, 42, nil)
			},
			want: &domain.Page[*domain.SessionEvent]{
				Items:  []*domain.SessionEvent{{ID: "e1"}},
				Total:  42,
				Limit:  domain.DefaultPageLimit,
				Offset: 5,
			},
		},
		{
			name:  "user log for an admin with manage-user rights",
			actor: admin,
			in: session.ListEventsInput{
				PageParams: domain.PageParams{Limit: 10},
				UserID:     ownerID,
			},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				gomock.InOrder(
					m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil),
					m.sessions.EXPECT().ListEvents(gomock.Any(), sessions.EventFilter{
						UserID: ownerID,
						Limit:  10,
					}).Return([]*domain.SessionEvent{}, 0, nil),
				)
			},
			want: &domain.Page[*domain.SessionEvent]{
				Items: []*domain.SessionEvent{},
				Limit: 10,
			},
		},
		{
			name:  "owner reads own log without a scope check",
			actor: owner,
			in:    session.ListEventsInput{UserID: ownerID},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.sessions.EXPECT().ListEvents(gomock.Any(), sessions.EventFilter{
					UserID: ownerID,
					Limit:  domain.DefaultPageLimit,
				}).Return([]*domain.SessionEvent{{ID: "e1"}}, 1, nil)
			},
			want: &domain.Page[*domain.SessionEvent]{
				Items: []*domain.SessionEvent{{ID: "e1"}},
				Total: 1,
				Limit: domain.DefaultPageLimit,
			},
		},
		{
			name:  "global log without User:Write is forbidden and not read",
			actor: admin,
			in:    session.ListEventsInput{},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.pdp.EXPECT().HasGlobal(adminID, domain.ObjectUser, domain.ActionWrite).Return(false)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "list session events: forbidden",
		},
		{
			name:  "global log unauthenticated",
			actor: anon,
			in:    session.ListEventsInput{},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
			},
			errIs:   domain.ErrUnauthorized,
			wantErr: "list session events: unauthorized",
		},
		{
			name:  "user log unauthenticated",
			actor: anon,
			in:    session.ListEventsInput{UserID: ownerID},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
			},
			errIs:   domain.ErrUnauthorized,
			wantErr: "list session events: unauthorized",
		},
		{
			name:  "user log denied by scope",
			actor: admin,
			in:    session.ListEventsInput{UserID: ownerID},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(domain.ErrForbidden)
			},
			errIs:   domain.ErrForbidden,
			wantErr: "list session events: manage user sessions: forbidden",
		},
		{
			name:  "user log anti-escalation",
			actor: admin,
			in:    session.ListEventsInput{UserID: ownerID},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).
					Return(domain.ErrPermissionEscalation)
			},
			errIs:   domain.ErrPermissionEscalation,
			wantErr: "list session events: manage user sessions: permission escalation",
		},
		{
			name:     "empty window (from equals to) is rejected before any read",
			actor:    admin,
			in:       session.ListEventsInput{From: from, To: from},
			mockFunc: func(mocks) {},
			wantErr:  "validation: to: to must be after from",
		},
		{
			name:     "from after to is rejected before any read",
			actor:    admin,
			in:       session.ListEventsInput{From: to, To: from},
			mockFunc: func(mocks) {},
			wantErr:  "validation: to: to must be after from",
		},
		{
			name:  "service failure",
			actor: owner,
			in:    session.ListEventsInput{UserID: ownerID},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.sessions.EXPECT().ListEvents(gomock.Any(), sessions.EventFilter{
					UserID: ownerID,
					Limit:  domain.DefaultPageLimit,
				}).Return(nil, 0, errors.New("db down"))
			},
			wantErr: "list session events: list events: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().ListEvents(t.Context(), tt.actor, tt.in)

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
