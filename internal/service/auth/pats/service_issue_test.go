package pats_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	pats_mock "github.com/sergeyslonimsky/elara/internal/service/auth/pats/mocks"
)

// testLimits are deliberately not the production defaults (720h / 8760h), so
// a test passes only when the service honours the limits it was given.
var testLimits = pats.Limits{DefaultTTL: 2 * time.Hour, MaxTTL: 5 * time.Hour}

type mocks struct {
	repo   *pats_mock.MockRepository
	events *pats_mock.MockEventRepository
	clock  *pats_mock.MockClock
}

func newMocks(ctrl *gomock.Controller) mocks {
	return mocks{
		repo:   pats_mock.NewMockRepository(ctrl),
		events: pats_mock.NewMockEventRepository(ctrl),
		clock:  pats_mock.NewMockClock(ctrl),
	}
}

func (m mocks) service() *pats.Service {
	return pats.New(m.repo, m.events, m.clock, testLimits)
}

// eventMatcher matches a PATEvent by everything but its generated ID. When
// want.PATID is empty the PAT ID is generated too and only has to be set.
func eventMatcher(want domain.PATEvent) gomock.Matcher {
	return gomock.Cond(func(e *domain.PATEvent) bool {
		got := *e
		got.ID = ""

		if want.PATID == "" {
			if got.PATID == "" {
				return false
			}

			got.PATID = ""
		}

		return e.ID != "" && got == want
	})
}

func TestService_Issue(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	inOneHour := now.Add(time.Hour)
	atMax := now.Add(testLimits.MaxTTL)
	// The service tolerates one minute of client clock skew above MaxTTL.
	atMaxWithSkew := now.Add(testLimits.MaxTTL + time.Minute)
	overMax := now.Add(testLimits.MaxTTL + time.Minute + time.Nanosecond)
	past := now.Add(-time.Second)

	errDB := errors.New("db down")

	tests := []struct {
		name     string
		params   pats.IssueParams
		mockFunc func(m mocks)
		wantErr  string
		want     domain.PAT // ID and SecretHash are generated and checked separately
	}{
		{
			name:   "omitted expiry gets the configured default",
			params: pats.IssueParams{UserID: "u1", Name: "laptop", IP: "10.0.0.1"},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Create(gomock.Any(), gomock.AssignableToTypeOf(&domain.PAT{})).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), eventMatcher(domain.PATEvent{
					UserID:    "u1",
					Type:      domain.PATEventCreated,
					ActorID:   "u1",
					IP:        "10.0.0.1",
					Timestamp: now,
				})).Return(nil)
			},
			want: domain.PAT{
				UserID:    "u1",
				Name:      "laptop",
				CreatedAt: now,
				ExpiresAt: now.Add(testLimits.DefaultTTL),
			},
		},
		{
			name: "explicit expiry within the max is kept; name trimmed and scope normalized byte for byte",
			params: pats.IssueParams{
				UserID:    "u1",
				Name:      "  ci  ",
				Scope:     domain.PATScope{ReadOnly: true, Namespaces: []string{"prod", " dev", "prod", "My_App"}},
				ExpiresAt: &inOneHour,
			},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Create(gomock.Any(), gomock.AssignableToTypeOf(&domain.PAT{})).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), gomock.AssignableToTypeOf(&domain.PATEvent{})).Return(nil)
			},
			want: domain.PAT{
				UserID:    "u1",
				Name:      "ci",
				Scope:     domain.PATScope{ReadOnly: true, Namespaces: []string{" dev", "My_App", "prod"}},
				CreatedAt: now,
				ExpiresAt: inOneHour,
			},
		},
		{
			name:   "expiry exactly at the max is allowed",
			params: pats.IssueParams{UserID: "u1", Name: "n", ExpiresAt: &atMax},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Create(gomock.Any(), gomock.AssignableToTypeOf(&domain.PAT{})).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), gomock.AssignableToTypeOf(&domain.PATEvent{})).Return(nil)
			},
			want: domain.PAT{UserID: "u1", Name: "n", CreatedAt: now, ExpiresAt: atMax},
		},
		{
			name:   "expiry at the max plus the clock-skew allowance is allowed",
			params: pats.IssueParams{UserID: "u1", Name: "n", ExpiresAt: &atMaxWithSkew},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Create(gomock.Any(), gomock.AssignableToTypeOf(&domain.PAT{})).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), gomock.AssignableToTypeOf(&domain.PATEvent{})).Return(nil)
			},
			want: domain.PAT{UserID: "u1", Name: "n", CreatedAt: now, ExpiresAt: atMaxWithSkew},
		},
		{
			name:   "expiry beyond the max plus the skew allowance is a validation error",
			params: pats.IssueParams{UserID: "u1", Name: "n", ExpiresAt: &overMax},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			wantErr: "validation: expiresAt: expires_at must be at most 5h0m0s from now",
		},
		{
			name:   "expiry equal to now is a validation error",
			params: pats.IssueParams{UserID: "u1", Name: "n", ExpiresAt: &now},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			wantErr: "validation: expiresAt: expires_at must be in the future",
		},
		{
			name:   "expiry in the past is a validation error",
			params: pats.IssueParams{UserID: "u1", Name: "n", ExpiresAt: &past},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			wantErr: "validation: expiresAt: expires_at must be in the future",
		},
		{
			name:   "invalid scope namespace is a validation error",
			params: pats.IssueParams{UserID: "u1", Name: "n", Scope: domain.PATScope{Namespaces: []string{"bad/ns"}}},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			wantErr: `pats: issue: validation: scope.namespaces: scope.namespaces must not contain "/"`,
		},
		{
			name:   "wildcard scope namespace is a validation error",
			params: pats.IssueParams{UserID: "u1", Name: "n", Scope: domain.PATScope{Namespaces: []string{"*"}}},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
			},
			wantErr: `pats: issue: validation: scope.namespaces: scope.namespaces must not be "*"`,
		},
		{
			name:   "repository failure",
			params: pats.IssueParams{UserID: "u1", Name: "n"},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Create(gomock.Any(), gomock.AssignableToTypeOf(&domain.PAT{})).Return(errDB)
			},
			wantErr: "pats: issue: db down",
		},
		{
			name:   "event failure",
			params: pats.IssueParams{UserID: "u1", Name: "n"},
			mockFunc: func(m mocks) {
				m.clock.EXPECT().Now().Return(now)
				m.repo.EXPECT().Create(gomock.Any(), gomock.AssignableToTypeOf(&domain.PAT{})).Return(nil)
				m.events.EXPECT().Append(gomock.Any(), gomock.AssignableToTypeOf(&domain.PATEvent{})).Return(errDB)
			},
			wantErr: "pats: issue: append created event: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, raw, err := m.service().Issue(t.Context(), tt.params)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, got)
				assert.Empty(t, raw)

				return
			}

			require.NoError(t, err)
			require.NotNil(t, got)

			assert.True(t, domain.IsPATSecret(raw))
			assert.Equal(t, domain.HashPATSecret(raw), got.SecretHash)
			assert.NotContains(t, got.SecretHash, raw)
			assert.NotEmpty(t, got.ID)

			gotCopy := *got
			gotCopy.ID, gotCopy.SecretHash = "", ""
			assert.Equal(t, tt.want, gotCopy)
		})
	}
}
