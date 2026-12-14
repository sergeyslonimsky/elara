package sessions

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	sessions_mock "github.com/sergeyslonimsky/elara/internal/service/auth/sessions/mocks"
)

func TestService_ListMine(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	userID := "user-list"

	tests := []struct {
		name     string
		mockFunc func(*gomock.Controller) *Service
		wantErr  string
		want     []*domain.Session
	}{
		{
			name: "returns active sessions newest first, ties by id",
			mockFunc: func(ctrl *gomock.Controller) *Service {
				repo := sessions_mock.NewMockRepository(ctrl)
				clk := sessions_mock.NewMockClock(ctrl)

				repo.EXPECT().ListActiveByUser(gomock.Any(), userID).Return([]*domain.Session{
					{ID: "s1", UserID: userID, CreatedAt: now.Add(-3 * time.Hour), ExpiresAt: now.Add(time.Hour)},
					{ID: "s3", UserID: userID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
					{ID: "s2", UserID: userID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
				}, nil)
				clk.EXPECT().Now().Return(now)

				return New(repo, nil, clk)
			},
			want: []*domain.Session{
				{ID: "s2", UserID: userID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
				{ID: "s3", UserID: userID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)},
				{ID: "s1", UserID: userID, CreatedAt: now.Add(-3 * time.Hour), ExpiresAt: now.Add(time.Hour)},
			},
		},
		{
			name: "expired sessions are dropped, expiry boundary included",
			mockFunc: func(ctrl *gomock.Controller) *Service {
				repo := sessions_mock.NewMockRepository(ctrl)
				clk := sessions_mock.NewMockClock(ctrl)

				repo.EXPECT().ListActiveByUser(gomock.Any(), userID).Return([]*domain.Session{
					{ID: "expired", UserID: userID, CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)},
					{ID: "boundary", UserID: userID, CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now},
					{ID: "live", UserID: userID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Second)},
				}, nil)
				clk.EXPECT().Now().Return(now)

				return New(repo, nil, clk)
			},
			want: []*domain.Session{
				{ID: "live", UserID: userID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Second)},
			},
		},
		{
			name: "all expired yields empty",
			mockFunc: func(ctrl *gomock.Controller) *Service {
				repo := sessions_mock.NewMockRepository(ctrl)
				clk := sessions_mock.NewMockClock(ctrl)

				repo.EXPECT().ListActiveByUser(gomock.Any(), userID).Return([]*domain.Session{
					{ID: "expired", UserID: userID, ExpiresAt: now.Add(-time.Hour)},
				}, nil)
				clk.EXPECT().Now().Return(now)

				return New(repo, nil, clk)
			},
			want: []*domain.Session{},
		},
		{
			name: "repo error propagated",
			mockFunc: func(ctrl *gomock.Controller) *Service {
				repo := sessions_mock.NewMockRepository(ctrl)

				repo.EXPECT().ListActiveByUser(gomock.Any(), userID).Return(nil, errors.New("db error"))

				return New(repo, nil, nil)
			},
			wantErr: "sessions: list mine: db error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut := tt.mockFunc(ctrl)

			got, err := sut.ListMine(t.Context(), userID)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_ListByUser(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	targetID := "target-user"

	tests := []struct {
		name     string
		mockFunc func(*gomock.Controller) *Service
		wantErr  string
		want     []*domain.Session
	}{
		{
			name: "returns every session, revoked and expired included, newest first",
			mockFunc: func(ctrl *gomock.Controller) *Service {
				repo := sessions_mock.NewMockRepository(ctrl)

				repo.EXPECT().ListByUser(gomock.Any(), targetID).Return([]*domain.Session{
					{ID: "old", UserID: targetID, CreatedAt: now.Add(-3 * time.Hour), ExpiresAt: now.Add(-time.Hour)},
					{
						ID: "revoked", UserID: targetID, CreatedAt: now.Add(-time.Hour),
						ExpiresAt: now.Add(time.Hour), RevokedAt: new(now.Add(-time.Minute)),
					},
					{ID: "b", UserID: targetID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
					{ID: "a", UserID: targetID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
				}, nil)

				return New(repo, nil, nil)
			},
			want: []*domain.Session{
				{ID: "a", UserID: targetID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
				{ID: "b", UserID: targetID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
				{
					ID: "revoked", UserID: targetID, CreatedAt: now.Add(-time.Hour),
					ExpiresAt: now.Add(time.Hour), RevokedAt: new(now.Add(-time.Minute)),
				},
				{ID: "old", UserID: targetID, CreatedAt: now.Add(-3 * time.Hour), ExpiresAt: now.Add(-time.Hour)},
			},
		},
		{
			name: "repo error propagated",
			mockFunc: func(ctrl *gomock.Controller) *Service {
				repo := sessions_mock.NewMockRepository(ctrl)

				repo.EXPECT().ListByUser(gomock.Any(), targetID).Return(nil, errors.New("storage error"))

				return New(repo, nil, nil)
			},
			wantErr: "sessions: list by user: storage error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut := tt.mockFunc(ctrl)

			got, err := sut.ListByUser(t.Context(), targetID)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_ListEvents(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	userID := "event-user"

	// stored is what a repo returns: oldest first.
	stored := func() []*domain.SessionEvent {
		return []*domain.SessionEvent{
			{ID: "e1", UserID: userID, Type: domain.SessionEventCreated, Timestamp: now},
			{ID: "e2", UserID: userID, Type: domain.SessionEventRefreshed, Timestamp: now.Add(time.Minute)},
			{ID: "e3", UserID: "other", Type: domain.SessionEventCreated, Timestamp: now.Add(2 * time.Minute)},
			{ID: "e4", UserID: userID, Type: domain.SessionEventRevokedByUser, Timestamp: now.Add(3 * time.Minute)},
		}
	}
	ev := func(i int) *domain.SessionEvent { return stored()[i-1] }

	allUsers := func(ctrl *gomock.Controller) *Service {
		evt := sessions_mock.NewMockEventRepository(ctrl)
		evt.EXPECT().ListAll(gomock.Any()).Return(stored(), nil)

		return New(nil, evt, nil)
	}

	tests := []struct {
		name      string
		filter    EventFilter
		mockFunc  func(*gomock.Controller) *Service
		wantErr   string
		want      []*domain.SessionEvent
		wantTotal int
	}{
		{
			name:   "user path reads the user index unpaginated and returns newest first",
			filter: EventFilter{UserID: userID},
			mockFunc: func(ctrl *gomock.Controller) *Service {
				evt := sessions_mock.NewMockEventRepository(ctrl)
				evt.EXPECT().ListByUser(gomock.Any(), userID, 0, 0).Return([]*domain.SessionEvent{
					ev(1), ev(2), ev(4),
				}, nil)

				return New(nil, evt, nil)
			},
			want:      []*domain.SessionEvent{ev(4), ev(2), ev(1)},
			wantTotal: 3,
		},
		{
			name:      "all-users path reads every event newest first",
			filter:    EventFilter{},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{ev(4), ev(3), ev(2), ev(1)},
			wantTotal: 4,
		},
		{
			name:      "type filter is exact",
			filter:    EventFilter{Type: domain.SessionEventCreated},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{ev(3), ev(1)},
			wantTotal: 2,
		},
		{
			name:      "from is inclusive",
			filter:    EventFilter{From: now.Add(time.Minute)},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{ev(4), ev(3), ev(2)},
			wantTotal: 3,
		},
		{
			name:      "to is exclusive",
			filter:    EventFilter{To: now.Add(2 * time.Minute)},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{ev(2), ev(1)},
			wantTotal: 2,
		},
		{
			name:      "from and to together",
			filter:    EventFilter{From: now.Add(time.Minute), To: now.Add(3 * time.Minute)},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{ev(3), ev(2)},
			wantTotal: 2,
		},
		{
			name:      "pagination windows the result, total counts every match",
			filter:    EventFilter{Limit: 2, Offset: 1},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{ev(3), ev(2)},
			wantTotal: 4,
		},
		{
			name: "visible drops hidden users before windowing, total counts only what is visible",
			filter: EventFilter{
				Limit:   1,
				Offset:  1,
				Visible: func(id string) bool { return id != "other" },
			},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{ev(2)},
			wantTotal: 3,
		},
		{
			name:      "offset past the end yields an empty page with the total",
			filter:    EventFilter{Limit: 2, Offset: 10},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{},
			wantTotal: 4,
		},
		{
			name:      "no match",
			filter:    EventFilter{Type: domain.SessionEventRevokedByAdmin},
			mockFunc:  allUsers,
			want:      []*domain.SessionEvent{},
			wantTotal: 0,
		},
		{
			name:   "user events repo error propagated",
			filter: EventFilter{UserID: userID},
			mockFunc: func(ctrl *gomock.Controller) *Service {
				evt := sessions_mock.NewMockEventRepository(ctrl)
				evt.EXPECT().ListByUser(gomock.Any(), userID, 0, 0).Return(nil, errors.New("event store error"))

				return New(nil, evt, nil)
			},
			wantErr: "sessions: list events: list user events: event store error",
		},
		{
			name:   "all events repo error propagated",
			filter: EventFilter{},
			mockFunc: func(ctrl *gomock.Controller) *Service {
				evt := sessions_mock.NewMockEventRepository(ctrl)
				evt.EXPECT().ListAll(gomock.Any()).Return(nil, errors.New("event store error"))

				return New(nil, evt, nil)
			},
			wantErr: "sessions: list events: list all events: event store error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut := tt.mockFunc(ctrl)

			got, total, err := sut.ListEvents(t.Context(), tt.filter)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantTotal, total)
		})
	}
}
