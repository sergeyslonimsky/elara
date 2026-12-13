package profile_test

import (
	"context"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/profile"
	profile_mock "github.com/sergeyslonimsky/elara/internal/handler/v2/profile/mocks"
	profilev1 "github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1"
	"github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
)

func TestHandler_CreateCLIAuthCode(t *testing.T) {
	t.Parallel()

	const (
		challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
		redirect  = "http://127.0.0.1:53682/callback"
	)

	userID := uuid.New()
	wantInput := clilogin.AuthorizeInput{UserID: userID, Challenge: challenge, RedirectURI: redirect}

	signedIn := func(ctx context.Context) context.Context {
		return authctx.WithSession(
			ctx,
			&domain.Session{ID: "s-1", UserID: userID.String(), ClientType: domain.ClientTypeWeb},
			&domain.User{ID: userID, Email: "u@example.com", Status: domain.UserStatusActive},
		)
	}

	tests := []struct {
		name     string
		mockFunc func(context.Context, *gomock.Controller) (*profile.Handler, context.Context)
		wantCode connect.Code
		wantErr  string
		want     string
	}{
		{
			name: "issues a code for the signed-in user",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*profile.Handler, context.Context) {
				ctx = signedIn(ctx)
				cli := profile_mock.NewMockcliLogin(ctrl)
				cli.EXPECT().Authorize(ctx, wantInput).Return("code-1", nil)

				return profile.New(nil, domain.AuthTypeBasicAuth, false, profile.WithCLILogin(cli)), ctx
			},
			want: "code-1",
		},
		{
			name: "without cli login the rpc is unimplemented",
			mockFunc: func(ctx context.Context, _ *gomock.Controller) (*profile.Handler, context.Context) {
				return profile.New(nil, domain.AuthTypeBasicAuth, false), signedIn(ctx)
			},
			wantCode: connect.CodeUnimplemented,
			wantErr:  "cli login is not available",
		},
		{
			name: "no user in context is unauthenticated and nothing is issued",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*profile.Handler, context.Context) {
				cli := profile_mock.NewMockcliLogin(ctrl)

				return profile.New(nil, domain.AuthTypeBasicAuth, false, profile.WithCLILogin(cli)), ctx
			},
			wantCode: connect.CodeUnauthenticated,
			wantErr:  domain.ErrUnauthorized.Error(),
		},
		{
			name: "too many pending codes is resource exhausted",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*profile.Handler, context.Context) {
				ctx = signedIn(ctx)
				cli := profile_mock.NewMockcliLogin(ctrl)
				cli.EXPECT().Authorize(ctx, wantInput).
					Return("", fmt.Errorf("authorize cli login: %w", domain.ErrTooManyRequests))

				return profile.New(nil, domain.AuthTypeBasicAuth, false, profile.WithCLILogin(cli)), ctx
			},
			wantCode: connect.CodeResourceExhausted,
			wantErr:  "authorize cli login: too many requests",
		},
		{
			name: "invalid input is invalid argument",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*profile.Handler, context.Context) {
				ctx = signedIn(ctx)
				cli := profile_mock.NewMockcliLogin(ctrl)
				cli.EXPECT().Authorize(ctx, wantInput).Return("", fmt.Errorf(
					"authorize cli login: %w",
					domain.NewValidationError("redirect_uri", "must carry an explicit port"),
				))

				return profile.New(nil, domain.AuthTypeBasicAuth, false, profile.WithCLILogin(cli)), ctx
			},
			wantCode: connect.CodeInvalidArgument,
			wantErr:  "authorize cli login: validation: redirect_uri: must carry an explicit port",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			h, ctx := tt.mockFunc(t.Context(), ctrl)

			resp, err := h.CreateCLIAuthCode(ctx, connect.NewRequest(&profilev1.CreateCLIAuthCodeRequest{
				CodeChallenge: challenge,
				RedirectUri:   redirect,
			}))

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Equal(t, tt.wantCode, connect.CodeOf(err))
				assert.Nil(t, resp)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, resp.Msg.GetCode())
		})
	}
}
