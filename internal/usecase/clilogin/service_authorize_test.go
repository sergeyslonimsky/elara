package clilogin_test

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/clicode"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
	clilogin_mock "github.com/sergeyslonimsky/elara/internal/usecase/clilogin/mocks"
)

// RFC 7636, appendix B.
const (
	testVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	testChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	testRedirect  = "http://127.0.0.1:53682/callback"
)

type mocks struct {
	txm      *storage_mock.MockManager
	codes    *clilogin_mock.MockcodeStore
	users    *clilogin_mock.MockuserGetter
	sessions *clilogin_mock.MocksessionsService
}

func setupService(t *testing.T, ctrl *gomock.Controller) (*clilogin.Service, mocks) {
	t.Helper()

	m := mocks{
		txm:      storage_mock.NewMockManager(ctrl),
		codes:    clilogin_mock.NewMockcodeStore(ctrl),
		users:    clilogin_mock.NewMockuserGetter(ctrl),
		sessions: clilogin_mock.NewMocksessionsService(ctrl),
	}

	return clilogin.New(m.txm, m.codes, m.users, m.sessions), m
}

func TestService_Authorize(t *testing.T) {
	t.Parallel()

	userID := uuid.New()

	tests := []struct {
		name     string
		input    clilogin.AuthorizeInput
		mockFunc func(*gomock.Controller) *clilogin.Service
		errIs    error
		wantErr  string
		want     string
	}{
		{
			name:  "issues a code bound to the challenge and redirect",
			input: clilogin.AuthorizeInput{UserID: userID, Challenge: testChallenge, RedirectURI: testRedirect},
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().
					Issue(clicode.IssueInput{UserID: userID, Challenge: testChallenge, RedirectURI: testRedirect}).
					Return("code-1", nil)

				return svc
			},
			want: "code-1",
		},
		{
			name:  "malformed challenge is a validation error",
			input: clilogin.AuthorizeInput{UserID: userID, Challenge: "short", RedirectURI: testRedirect},
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, _ := setupService(t, ctrl)

				return svc
			},
			wantErr: "authorize cli login: validation: code_challenge:",
		},
		{
			name: "non-loopback redirect is a validation error",
			input: clilogin.AuthorizeInput{
				UserID:      userID,
				Challenge:   testChallenge,
				RedirectURI: "https://evil.example.com/callback",
			},
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, _ := setupService(t, ctrl)

				return svc
			},
			wantErr: "authorize cli login: validation: redirect_uri:",
		},
		{
			name:  "store error is propagated",
			input: clilogin.AuthorizeInput{UserID: userID, Challenge: testChallenge, RedirectURI: testRedirect},
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().
					Issue(clicode.IssueInput{UserID: userID, Challenge: testChallenge, RedirectURI: testRedirect}).
					Return("", fmt.Errorf("issue cli code: pending codes for user: %w", domain.ErrTooManyRequests))

				return svc
			},
			errIs: domain.ErrTooManyRequests,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut := tt.mockFunc(ctrl)

			got, err := sut.Authorize(t.Context(), tt.input)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Empty(t, got)

				return
			}

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.True(t, domain.IsValidationError(err))
				assert.Empty(t, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
