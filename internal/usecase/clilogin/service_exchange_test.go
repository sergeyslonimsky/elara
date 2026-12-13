package clilogin_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/clicode"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
)

func TestService_Exchange(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	expiresAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	grant := clicode.Grant{
		UserID:      userID,
		Challenge:   testChallenge,
		RedirectURI: testRedirect,
		ExpiresAt:   expiresAt,
	}
	input := clilogin.ExchangeInput{
		Code:        "code-1",
		Verifier:    testVerifier,
		RedirectURI: testRedirect,
		IP:          "10.0.0.7",
		UserAgent:   "elara-cli/1.0",
	}

	passthroughTx := func(ctx context.Context, fn func(context.Context) error) error {
		return fn(ctx)
	}

	tests := []struct {
		name        string
		input       clilogin.ExchangeInput
		mockFunc    func(*gomock.Controller) *clilogin.Service
		errIs       error
		wantErr     string
		wantUser    *domain.User
		wantSession *domain.Session
	}{
		{
			name:  "opens a cli session for the approving user",
			input: input,
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				gomock.InOrder(
					m.codes.EXPECT().Take("code-1").Return(grant, nil),
					m.users.EXPECT().GetByID(gomock.Any(), userID).
						Return(&domain.User{ID: userID, Email: "u@example.com", Status: domain.UserStatusActive}, nil),
					m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(passthroughTx),
					m.sessions.EXPECT().Create(gomock.Any(), sessions.CreateParams{
						UserID:     userID.String(),
						ClientType: string(domain.ClientTypeCLI),
						IP:         "10.0.0.7",
						UserAgent:  "elara-cli/1.0",
					}).Return(&domain.Session{ID: "s-1", ClientType: domain.ClientTypeCLI}, nil),
				)

				return svc
			},
			wantUser:    &domain.User{ID: userID, Email: "u@example.com", Status: domain.UserStatusActive},
			wantSession: &domain.Session{ID: "s-1", ClientType: domain.ClientTypeCLI},
		},
		{
			name:  "unknown or spent code",
			input: input,
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().Take("code-1").
					Return(clicode.Grant{}, fmt.Errorf("take cli code: %w", domain.ErrInvalidCredential))

				return svc
			},
			errIs: domain.ErrInvalidCredential,
		},
		{
			name: "redirect uri differs from the approved one",
			input: clilogin.ExchangeInput{
				Code:        "code-1",
				Verifier:    testVerifier,
				RedirectURI: "http://127.0.0.1:1/callback",
			},
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().Take("code-1").Return(grant, nil)

				return svc
			},
			errIs: domain.ErrInvalidCredential,
		},
		{
			name: "verifier does not match the challenge",
			input: clilogin.ExchangeInput{
				Code:        "code-1",
				Verifier:    testVerifier[:42] + "x",
				RedirectURI: testRedirect,
			},
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().Take("code-1").Return(grant, nil)

				return svc
			},
			errIs: domain.ErrInvalidCredential,
		},
		{
			name:  "user deleted since the approval",
			input: input,
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().Take("code-1").Return(grant, nil)
				m.users.EXPECT().GetByID(gomock.Any(), userID).
					Return(nil, fmt.Errorf("user %s: %w", userID, storage.ErrResourceNotFound))

				return svc
			},
			errIs: domain.ErrInvalidCredential,
		},
		{
			name:  "user lookup failure",
			input: input,
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().Take("code-1").Return(grant, nil)
				m.users.EXPECT().GetByID(gomock.Any(), userID).Return(nil, errors.New("db failure"))

				return svc
			},
			wantErr: "exchange cli code: get user: db failure",
		},
		{
			name:  "deactivated user gets no session",
			input: input,
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().Take("code-1").Return(grant, nil)
				m.users.EXPECT().GetByID(gomock.Any(), userID).
					Return(&domain.User{ID: userID, Status: domain.UserStatusDeactivated}, nil)

				return svc
			},
			errIs: domain.ErrUserDeactivated,
		},
		{
			name:  "session create failure",
			input: input,
			mockFunc: func(ctrl *gomock.Controller) *clilogin.Service {
				svc, m := setupService(t, ctrl)
				m.codes.EXPECT().Take("code-1").Return(grant, nil)
				m.users.EXPECT().GetByID(gomock.Any(), userID).
					Return(&domain.User{ID: userID, Status: domain.UserStatusActive}, nil)
				m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(passthroughTx)
				m.sessions.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil, errors.New("db failure"))

				return svc
			},
			wantErr: "exchange cli code: create session: db failure",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut := tt.mockFunc(ctrl)

			user, sess, err := sut.Exchange(t.Context(), tt.input)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Nil(t, user)
				assert.Nil(t, sess)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, user)
				assert.Nil(t, sess)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantUser, user)
			assert.Equal(t, tt.wantSession, sess)
		})
	}
}
