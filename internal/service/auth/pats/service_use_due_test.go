package pats_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestService_UseDue(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	justUnderThrottle := now.Add(-59 * time.Second)
	atThrottle := now.Add(-60 * time.Second)
	afterThrottle := now.Add(-time.Hour)

	tests := []struct {
		name     string
		lastUsed *time.Time
		mockFunc func(m mocks)
		want     bool
	}{
		{
			name:     "never used is due",
			lastUsed: nil,
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now).AnyTimes()
			},
			want: true,
		},
		{
			name:     "used within the throttle window is not due",
			lastUsed: &justUnderThrottle,
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			want: false,
		},
		{
			name:     "used exactly one throttle window ago is due",
			lastUsed: &atThrottle,
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			want: true,
		},
		{
			name:     "used long ago is due",
			lastUsed: &afterThrottle,
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got := m.service().UseDue(&domain.PAT{ID: "p1", LastUsedAt: tt.lastUsed})

			assert.Equal(t, tt.want, got)
		})
	}
}
