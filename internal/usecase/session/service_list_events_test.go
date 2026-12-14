package session_test

import (
	"context"
	"errors"
	"reflect"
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
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)
				m.sessions.EXPECT().ListEvents(gomock.Any(), narrowed(sessions.EventFilter{
					Type:   domain.SessionEventRevokedByAdmin,
					From:   from,
					To:     to,
					Limit:  domain.DefaultPageLimit,
					Offset: 5,
				})).DoAndReturn(visibleOf(42, ev("e1", ownerID)))
			},
			want: &domain.Page[*domain.SessionEvent]{
				Items:  []*domain.SessionEvent{ev("e1", ownerID)},
				Total:  42,
				Limit:  domain.DefaultPageLimit,
				Offset: 5,
			},
		},
		{
			name:  "global log hides users above the caller and asks once per user",
			actor: admin,
			in:    session.ListEventsInput{},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.pdp.EXPECT().HasGlobal(adminID, domain.ObjectUser, domain.ActionWrite).Return(true)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, superID).
					Return(domain.ErrPermissionEscalation)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, outsiderID).Return(domain.ErrForbidden)
				m.sessions.EXPECT().ListEvents(gomock.Any(), narrowed(sessions.EventFilter{
					Limit: domain.DefaultPageLimit,
				})).DoAndReturn(visibleOf(0,
					ev("e1", superID),
					ev("e2", adminID),
					ev("e3", ownerID),
					ev("e4", superID),
					ev("e5", outsiderID),
					ev("e6", ownerID),
				))
			},
			want: &domain.Page[*domain.SessionEvent]{
				Items: []*domain.SessionEvent{ev("e2", adminID), ev("e3", ownerID), ev("e6", ownerID)},
				Total: 3,
				Limit: domain.DefaultPageLimit,
			},
		},
		{
			name:  "global log fails when a user's rights cannot be resolved",
			actor: admin,
			in:    session.ListEventsInput{},
			mockFunc: func(m mocks) {
				m.passReadTx(1)
				m.pdp.EXPECT().HasGlobal(adminID, domain.ObjectUser, domain.ActionWrite).Return(true)
				m.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(errors.New("casbin down"))
				m.sessions.EXPECT().ListEvents(gomock.Any(), narrowed(sessions.EventFilter{
					Limit: domain.DefaultPageLimit,
				})).DoAndReturn(visibleOf(0, ev("e1", ownerID)))
			},
			wantErr: "list session events: resolve audit visibility of user " + ownerID + ": casbin down",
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

const (
	superID    = "00000000-0000-0000-0000-00000000000c"
	outsiderID = "00000000-0000-0000-0000-00000000000d"
)

func ev(id, userID string) *domain.SessionEvent {
	return &domain.SessionEvent{ID: id, UserID: userID}
}

// narrowed matches a filter equal to want apart from Visible, which must be
// set: the global log is always narrowed to the users the caller may manage.
func narrowed(want sessions.EventFilter) gomock.Matcher {
	return gomock.Cond(func(got sessions.EventFilter) bool {
		visible := got.Visible
		got.Visible = nil

		return visible != nil && reflect.DeepEqual(want, got)
	})
}

// visibleOf stands in for the store: it keeps the events the filter's Visible
// accepts, in order, and reports their count, or total when it is non-zero.
func visibleOf(
	total int,
	events ...*domain.SessionEvent,
) func(context.Context, sessions.EventFilter) ([]*domain.SessionEvent, int, error) {
	return func(_ context.Context, f sessions.EventFilter) ([]*domain.SessionEvent, int, error) {
		kept := make([]*domain.SessionEvent, 0, len(events))
		for _, e := range events {
			if f.Visible(e.UserID) {
				kept = append(kept, e)
			}
		}

		if total == 0 {
			total = len(kept)
		}

		return kept, total, nil
	}
}
