package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/domain"
	authhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/auth"
	capabilitieshandler "github.com/sergeyslonimsky/elara/internal/handler/v2/capabilities"
	profilehandler "github.com/sergeyslonimsky/elara/internal/handler/v2/profile"
	profile_mock "github.com/sergeyslonimsky/elara/internal/handler/v2/profile/mocks"
	authv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1/authv1connect"
	profilev1 "github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1/profilev1connect"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	sessionrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/session"
	userrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/user"
	"github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
	"github.com/sergeyslonimsky/elara/test/bbolttest"
)

// muxServer mounts V2Routes on a plain ServeMux.
type muxServer struct {
	mux *http.ServeMux
}

func (m muxServer) Mount(pattern string, handler http.Handler) {
	m.mux.Handle(pattern, handler)
}

// cliRoutesEnv is V2Routes over the real auth interceptor, sessions service
// and user repository; only the CLI login usecase behind ProfileService is
// mocked, so a call reaching it is visible.
type cliRoutesEnv struct {
	srv      *httptest.Server
	sessions *sessions.Service
	users    *userrepo.Repository
	cli      *profile_mock.MockcliLogin
}

func newCLIRoutesEnv(t *testing.T, ctrl *gomock.Controller) cliRoutesEnv {
	t.Helper()

	stack := bbolttest.OpenStack(t)
	users := userrepo.NewRepository(stack.PkgManager)
	sessionSvc := sessions.New(
		sessionrepo.NewRepository(stack.PkgManager),
		sessionrepo.NewEventRepository(stack.PkgManager),
		sessions.RealClock{},
	)
	cli := profile_mock.NewMockcliLogin(ctrl)

	var cfg config.Config
	cfg.UI.Auth.Type = domain.AuthTypeBasicAuth

	handlers := &V2Handlers{
		// The AuthService has no CLI login wired, so a request that gets
		// through to the handler answers Unimplemented.
		Auth:         authhandler.NewHandler(nil, domain.AuthTypeBasicAuth, false),
		Profile:      profilehandler.New(nil, domain.AuthTypeBasicAuth, false, profilehandler.WithCLILogin(cli)),
		Capabilities: capabilitieshandler.New(false, false, false),
	}

	mux := http.NewServeMux()
	V2Routes(muxServer{mux: mux}, handlers, sessionSvc, users, cfg)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return cliRoutesEnv{srv: srv, sessions: sessionSvc, users: users, cli: cli}
}

// bearerFor creates userID's user with the given flag and opens a CLI
// session for them; it returns the session id.
func (e cliRoutesEnv) bearerFor(t *testing.T, userID uuid.UUID, passwordChangeRequired bool) string {
	t.Helper()

	require.NoError(t, e.users.Create(t.Context(), &domain.User{
		ID:                     userID,
		Email:                  userID.String() + "@example.com",
		Status:                 domain.UserStatusActive,
		PasswordChangeRequired: passwordChangeRequired,
	}))

	sess, err := e.sessions.Create(t.Context(), sessions.CreateParams{
		UserID:     userID.String(),
		ClientType: string(domain.ClientTypeWeb),
	})
	require.NoError(t, err)

	return sess.ID
}

func TestV2Routes_CreateCLIAuthCode(t *testing.T) {
	t.Parallel()

	const (
		challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
		redirect  = "http://127.0.0.1:53682/callback"
	)

	userID := uuid.New()

	tests := []struct {
		name string
		// setup prepares env and returns the Authorization header to send.
		setup    func(t *testing.T, env cliRoutesEnv) string
		wantCode connect.Code
		wantErr  string
		want     string
	}{
		{
			name: "signed-in user reaches the handler",
			setup: func(t *testing.T, env cliRoutesEnv) string {
				t.Helper()

				sessionID := env.bearerFor(t, userID, false)
				env.cli.EXPECT().
					Authorize(gomock.Any(), clilogin.AuthorizeInput{
						UserID:      userID,
						Challenge:   challenge,
						RedirectURI: redirect,
					}).
					Return("code-1", nil)

				return "Bearer " + sessionID
			},
			want: "code-1",
		},
		{
			name: "no credentials is rejected by the interceptor",
			setup: func(t *testing.T, _ cliRoutesEnv) string {
				t.Helper()

				return ""
			},
			wantCode: connect.CodeUnauthenticated,
			wantErr:  "unauthorized",
		},
		{
			name: "unknown session is rejected by the interceptor",
			setup: func(t *testing.T, _ cliRoutesEnv) string {
				t.Helper()

				return "Bearer no-such-session"
			},
			wantCode: connect.CodeUnauthenticated,
			wantErr:  "unauthenticated",
		},
		{
			name: "pending password change cannot approve a cli login",
			setup: func(t *testing.T, env cliRoutesEnv) string {
				t.Helper()

				return "Bearer " + env.bearerFor(t, userID, true)
			},
			wantCode: connect.CodePermissionDenied,
			wantErr:  domain.ErrPasswordChangeRequired.Error(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			env := newCLIRoutesEnv(t, ctrl)
			authorization := tt.setup(t, env)

			client := profilev1connect.NewProfileServiceClient(env.srv.Client(), env.srv.URL)
			req := connect.NewRequest(&profilev1.CreateCLIAuthCodeRequest{
				CodeChallenge: challenge,
				RedirectUri:   redirect,
			})

			if authorization != "" {
				req.Header().Set("Authorization", authorization)
			}

			resp, err := client.CreateCLIAuthCode(t.Context(), req)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Equal(t, tt.wantCode, connect.CodeOf(err))

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, resp.Msg.GetCode())
		})
	}
}

func TestV2Routes_ExchangeCLIAuthCode_IsPublic(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	env := newCLIRoutesEnv(t, ctrl)

	client := authv1connect.NewAuthServiceClient(env.srv.Client(), env.srv.URL)

	_, err := client.ExchangeCLIAuthCode(t.Context(), connect.NewRequest(&authv1.ExchangeCLIAuthCodeRequest{
		Code:         "code-1",
		CodeVerifier: "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk",
		RedirectUri:  "http://127.0.0.1:53682/callback",
	}))

	// Unimplemented comes from the handler itself (no CLI login wired): the
	// request got past the interceptors without any credentials.
	require.ErrorContains(t, err, "cli login is not available")
	assert.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}
