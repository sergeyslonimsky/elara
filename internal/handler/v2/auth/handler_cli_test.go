package auth_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/auth"
	auth_mock "github.com/sergeyslonimsky/elara/internal/handler/v2/auth/mocks"
	authv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1"
	"github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
)

func TestHandler_ExchangeCLIAuthCode(t *testing.T) {
	t.Parallel()

	expiresAt := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	wantInput := clilogin.ExchangeInput{
		Code:        "code-1",
		Verifier:    "verifier-1",
		RedirectURI: "http://127.0.0.1:53682/callback",
		IP:          "10.0.0.7",
		UserAgent:   "elara-cli/1.0",
	}

	tests := []struct {
		name     string
		mockFunc func(*gomock.Controller) *auth.Handler
		wantCode connect.Code
		wantErr  string
		want     *authv1.ExchangeCLIAuthCodeResponse
	}{
		{
			name: "returns the cli session",
			mockFunc: func(ctrl *gomock.Controller) *auth.Handler {
				cli := auth_mock.NewMockcliLogin(ctrl)
				cli.EXPECT().Exchange(gomock.Any(), wantInput).Return(
					&domain.User{Email: "u@example.com"},
					&domain.Session{ID: "s-1", ExpiresAt: expiresAt},
					nil,
				)

				return auth.NewHandler(nil, domain.AuthTypeBasicAuth, false, auth.WithCLILogin(cli))
			},
			want: &authv1.ExchangeCLIAuthCodeResponse{
				SessionId: "s-1",
				ExpiresAt: timestamppb.New(expiresAt),
				Email:     "u@example.com",
			},
		},
		{
			name: "without cli login the rpc is unimplemented",
			mockFunc: func(_ *gomock.Controller) *auth.Handler {
				return auth.NewHandler(nil, domain.AuthTypeBasicAuth, false)
			},
			wantCode: connect.CodeUnimplemented,
			wantErr:  "cli login is not available",
		},
		{
			name: "invalid code is unauthenticated",
			mockFunc: func(ctrl *gomock.Controller) *auth.Handler {
				cli := auth_mock.NewMockcliLogin(ctrl)
				cli.EXPECT().Exchange(gomock.Any(), wantInput).
					Return(nil, nil, fmt.Errorf("exchange cli code: %w", domain.ErrInvalidCredential))

				return auth.NewHandler(nil, domain.AuthTypeBasicAuth, false, auth.WithCLILogin(cli))
			},
			wantCode: connect.CodeUnauthenticated,
			wantErr:  "exchange cli code: invalid credential",
		},
		{
			name: "deactivated user is permission denied",
			mockFunc: func(ctrl *gomock.Controller) *auth.Handler {
				cli := auth_mock.NewMockcliLogin(ctrl)
				cli.EXPECT().Exchange(gomock.Any(), wantInput).
					Return(nil, nil, fmt.Errorf("exchange cli code: %w", domain.ErrUserDeactivated))

				return auth.NewHandler(nil, domain.AuthTypeBasicAuth, false, auth.WithCLILogin(cli))
			},
			wantCode: connect.CodePermissionDenied,
			wantErr:  "exchange cli code:",
		},
		{
			name: "unexpected failure is internal",
			mockFunc: func(ctrl *gomock.Controller) *auth.Handler {
				cli := auth_mock.NewMockcliLogin(ctrl)
				cli.EXPECT().Exchange(gomock.Any(), wantInput).Return(nil, nil, errors.New("db failure"))

				return auth.NewHandler(nil, domain.AuthTypeBasicAuth, false, auth.WithCLILogin(cli))
			},
			wantCode: connect.CodeInternal,
			wantErr:  "db failure",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			h := tt.mockFunc(ctrl)

			req := connect.NewRequest(&authv1.ExchangeCLIAuthCodeRequest{
				Code:         "code-1",
				CodeVerifier: "verifier-1",
				RedirectUri:  "http://127.0.0.1:53682/callback",
			})
			req.Header().Set("X-Forwarded-For", "10.0.0.7")
			req.Header().Set("User-Agent", "elara-cli/1.0")

			resp, err := h.ExchangeCLIAuthCode(t.Context(), req)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Equal(t, tt.wantCode, connect.CodeOf(err))
				assert.Nil(t, resp)

				return
			}

			require.NoError(t, err)
			assert.True(t, proto.Equal(tt.want, resp.Msg), "got %v", resp.Msg)
			assert.Empty(t, resp.Header().Values("Set-Cookie"), "the cli keeps the session id itself")
		})
	}
}
