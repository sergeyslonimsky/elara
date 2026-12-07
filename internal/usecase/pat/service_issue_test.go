package pat_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/usecase/pat"
)

func TestService_Issue(t *testing.T) {
	t.Parallel()

	expiresAt := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	scope := domain.PATScope{ReadOnly: true, Namespaces: []string{"prod"}}

	tests := []struct {
		name     string
		actor    domain.AuthInfo
		input    pat.IssueInput
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		// wantValidation: the error must stay a validation error so the
		// handler maps it to InvalidArgument.
		wantValidation bool
		wantPAT        *domain.PAT
		wantSecret     string
	}{
		{
			name:  "owner is always the caller",
			actor: owner,
			input: pat.IssueInput{Name: "laptop", Scope: scope, ExpiresAt: &expiresAt, IP: "10.0.0.1"},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Issue(gomock.Any(), pats.IssueParams{
					UserID:    "owner",
					Name:      "laptop",
					Scope:     scope,
					ExpiresAt: &expiresAt,
					IP:        "10.0.0.1",
				}).Return(&domain.PAT{ID: "p1", UserID: "owner"}, "elp_raw", nil)
			},
			wantPAT:    &domain.PAT{ID: "p1", UserID: "owner"},
			wantSecret: "elp_raw",
		},
		{
			name:  "omitted expiry is passed on as nil for the service default",
			actor: owner,
			input: pat.IssueInput{Name: "laptop"},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Issue(gomock.Any(), pats.IssueParams{UserID: "owner", Name: "laptop"}).
					Return(&domain.PAT{ID: "p1", UserID: "owner"}, "elp_raw", nil)
			},
			wantPAT:    &domain.PAT{ID: "p1", UserID: "owner"},
			wantSecret: "elp_raw",
		},
		{
			name:     "unauthenticated",
			actor:    anon,
			input:    pat.IssueInput{Name: "laptop"},
			mockFunc: func(mocks) {},
			errIs:    domain.ErrUnauthorized,
		},
		{
			name:  "validation error from the service is kept",
			actor: owner,
			input: pat.IssueInput{Name: "laptop", ExpiresAt: &expiresAt},
			mockFunc: func(m mocks) {
				m.passTx(1)
				m.pats.EXPECT().Issue(gomock.Any(), gomock.AssignableToTypeOf(pats.IssueParams{})).
					Return(nil, "", domain.NewValidationError("expiresAt", "expires_at must be at most 5h0m0s from now"))
			},
			wantErr:        "issue pat: validation: expiresAt: expires_at must be at most 5h0m0s from now",
			wantValidation: true,
		},
		{
			name:  "transaction failure",
			actor: owner,
			input: pat.IssueInput{Name: "laptop"},
			mockFunc: func(m mocks) {
				m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).Return(errors.New("commit failed"))
			},
			wantErr: "issue pat: commit failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, secret, err := m.service().Issue(t.Context(), tt.actor, tt.input)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Equal(t, tt.wantValidation, domain.IsValidationError(err))

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantPAT, got)
			assert.Equal(t, tt.wantSecret, secret)
		})
	}
}
