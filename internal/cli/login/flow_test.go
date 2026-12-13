package login_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sergeyslonimsky/elara/internal/cli/login"
	login_mock "github.com/sergeyslonimsky/elara/internal/cli/login/mocks"
	"github.com/sergeyslonimsky/elara/internal/domain"
	authv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1"
)

const testServer = "https://elara.example.com"

// consent is what the flow sent the browser to.
type consent struct {
	challenge   string
	state       string
	redirectURI string
}

// browserReply is what the loopback listener answered the browser.
type browserReply struct {
	status int
	body   string
	err    error
}

// matchesConsent matches the exchange request against the consent the
// browser saw; the verifier and port are random, so they can only be checked
// against each other.
func matchesConsent(seen *consent, code string) gomock.Matcher {
	return gomock.Cond(func(req *connect.Request[authv1.ExchangeCLIAuthCodeRequest]) bool {
		msg := req.Msg

		return msg.GetCode() == code &&
			msg.GetRedirectUri() == seen.redirectURI &&
			domain.PKCEChallengeS256(msg.GetCodeVerifier()) == seen.challenge
	})
}

func TestFlow_Run(t *testing.T) {
	t.Parallel()

	expiresAt := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

	tests := []struct {
		name    string
		server  string
		timeout time.Duration
		// callback builds the query the browser brings back to the listener;
		// nil means the browser never comes back.
		callback func(seen consent) url.Values
		// cancelInBrowser cancels the login's context instead of a callback.
		cancelInBrowser bool
		mockFunc        func(*gomock.Controller, *consent) *login_mock.Mockexchanger
		errIs           error
		wantErr         string
		want            login.Result
		wantReply       browserReply
	}{
		{
			name:   "approved login is exchanged for a session",
			server: testServer + "/",
			callback: func(seen consent) url.Values {
				return url.Values{"code": {"code-1"}, "state": {seen.state}}
			},
			mockFunc: func(ctrl *gomock.Controller, seen *consent) *login_mock.Mockexchanger {
				ex := login_mock.NewMockexchanger(ctrl)
				ex.EXPECT().
					ExchangeCLIAuthCode(gomock.Any(), matchesConsent(seen, "code-1")).
					Return(connect.NewResponse(&authv1.ExchangeCLIAuthCodeResponse{
						SessionId: "s-1",
						Email:     "u@example.com",
						ExpiresAt: timestamppb.New(expiresAt),
					}), nil)

				return ex
			},
			want:      login.Result{SessionID: "s-1", Email: "u@example.com", ExpiresAt: expiresAt},
			wantReply: browserReply{status: http.StatusOK, body: "close this tab"},
		},
		{
			name:   "callback with a foreign state is refused",
			server: testServer,
			callback: func(_ consent) url.Values {
				return url.Values{"code": {"code-1"}, "state": {"forged"}}
			},
			mockFunc: func(ctrl *gomock.Controller, _ *consent) *login_mock.Mockexchanger {
				return login_mock.NewMockexchanger(ctrl)
			},
			errIs:     login.ErrStateMismatch,
			wantReply: browserReply{status: http.StatusBadRequest, body: "Login failed"},
		},
		{
			name:   "denied in the browser",
			server: testServer,
			callback: func(seen consent) url.Values {
				return url.Values{"error": {"access_denied"}, "state": {seen.state}}
			},
			mockFunc: func(ctrl *gomock.Controller, _ *consent) *login_mock.Mockexchanger {
				return login_mock.NewMockexchanger(ctrl)
			},
			errIs:     login.ErrDenied,
			wantReply: browserReply{status: http.StatusBadRequest, body: "Login failed"},
		},
		{
			name:   "other browser error",
			server: testServer,
			callback: func(seen consent) url.Values {
				return url.Values{"error": {"server_error"}, "state": {seen.state}}
			},
			mockFunc: func(ctrl *gomock.Controller, _ *consent) *login_mock.Mockexchanger {
				return login_mock.NewMockexchanger(ctrl)
			},
			wantErr:   "login failed in the browser: server_error",
			wantReply: browserReply{status: http.StatusBadRequest, body: "Login failed"},
		},
		{
			name:   "callback without a code",
			server: testServer,
			callback: func(seen consent) url.Values {
				return url.Values{"state": {seen.state}}
			},
			mockFunc: func(ctrl *gomock.Controller, _ *consent) *login_mock.Mockexchanger {
				return login_mock.NewMockexchanger(ctrl)
			},
			wantErr:   "login callback carried no code",
			wantReply: browserReply{status: http.StatusBadRequest, body: "Login failed"},
		},
		{
			name:    "browser never comes back",
			server:  testServer,
			timeout: 50 * time.Millisecond,
			mockFunc: func(ctrl *gomock.Controller, _ *consent) *login_mock.Mockexchanger {
				return login_mock.NewMockexchanger(ctrl)
			},
			errIs:   login.ErrTimeout,
			wantErr: "after 50ms: login timed out waiting for the browser",
		},
		{
			name:            "cancelled while waiting",
			server:          testServer,
			cancelInBrowser: true,
			mockFunc: func(ctrl *gomock.Controller, _ *consent) *login_mock.Mockexchanger {
				return login_mock.NewMockexchanger(ctrl)
			},
			errIs:   context.Canceled,
			wantErr: "login cancelled: context canceled",
		},
		{
			name:   "exchange failure is propagated",
			server: testServer,
			callback: func(seen consent) url.Values {
				return url.Values{"code": {"code-1"}, "state": {seen.state}}
			},
			mockFunc: func(ctrl *gomock.Controller, seen *consent) *login_mock.Mockexchanger {
				ex := login_mock.NewMockexchanger(ctrl)
				ex.EXPECT().
					ExchangeCLIAuthCode(gomock.Any(), matchesConsent(seen, "code-1")).
					Return(nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid credential")))

				return ex
			},
			wantErr:   "exchange login code: unauthenticated: invalid credential",
			wantReply: browserReply{status: http.StatusOK, body: "close this tab"},
		},
		{
			name:   "server url with a non-http scheme",
			server: "ftp://elara.example.com",
			mockFunc: func(ctrl *gomock.Controller, _ *consent) *login_mock.Mockexchanger {
				return login_mock.NewMockexchanger(ctrl)
			},
			wantErr: `server url "ftp://elara.example.com": server url scheme must be http or https`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			seen := &consent{}
			replies := make(chan browserReply, 1)

			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)

			flow := login.Flow{
				Server:    tt.server,
				Exchanger: tt.mockFunc(ctrl, seen),
				Timeout:   tt.timeout,
				OpenBrowser: func(raw string) error {
					*seen = parseConsent(t, raw)

					switch {
					case tt.cancelInBrowser:
						cancel()
					case tt.callback != nil:
						go func() { replies <- visit(t.Context(), seen.redirectURI, tt.callback(*seen)) }()
					}

					return nil
				},
			}

			got, err := flow.Run(ctx)

			if tt.wantReply != (browserReply{}) {
				reply := <-replies
				require.NoError(t, reply.err)
				assert.Equal(t, tt.wantReply.status, reply.status)
				assert.Contains(t, reply.body, tt.wantReply.body)
			}

			if tt.errIs != nil || tt.wantErr != "" {
				if tt.errIs != nil {
					require.ErrorIs(t, err, tt.errIs)
				}

				if tt.wantErr != "" {
					require.EqualError(t, err, tt.wantErr)
				}

				assert.Equal(t, login.Result{}, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// parseConsent checks the consent URL the flow opens and returns its parts.
func parseConsent(t *testing.T, raw string) consent {
	t.Helper()

	u, err := url.Parse(raw)
	require.NoError(t, err)
	assert.Equal(t, testServer+"/auth/cli", u.Scheme+"://"+u.Host+u.Path)

	q := u.Query()
	seen := consent{
		challenge:   q.Get("challenge"),
		state:       q.Get("state"),
		redirectURI: q.Get("redirect_uri"),
	}

	require.NoError(t, domain.ValidatePKCEChallenge(seen.challenge))
	require.NoError(t, domain.ValidateCLIRedirectURI(seen.redirectURI))
	assert.NotEmpty(t, seen.state)

	redirect, err := url.Parse(seen.redirectURI)
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1", redirect.Hostname())

	return seen
}

// visit is the browser following the redirect back to the CLI. It runs off
// the test goroutine, so it reports failures in the reply instead of failing
// the test itself.
func visit(ctx context.Context, redirectURI string, query url.Values) browserReply {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, redirectURI+"?"+query.Encode(), http.NoBody)
	if err != nil {
		return browserReply{err: err}
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return browserReply{err: err}
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)

	return browserReply{status: resp.StatusCode, body: string(body), err: err}
}
