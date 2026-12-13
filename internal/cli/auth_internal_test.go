package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sergeyslonimsky/elara/internal/cli/credentials"
	authv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1/authv1connect"
	profilev1 "github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1/profilev1connect"
)

// fakeProfile is the server side of the ProfileService calls the CLI makes.
// It records the Authorization header each call carried.
type fakeProfile struct {
	profilev1connect.UnimplementedProfileServiceHandler

	err   error
	email string

	mu    sync.Mutex
	auths []string
}

func (f *fakeProfile) Logout(
	_ context.Context,
	req *connect.Request[profilev1.LogoutRequest],
) (*connect.Response[profilev1.LogoutResponse], error) {
	f.record(req.Header())

	if f.err != nil {
		return nil, f.err
	}

	return connect.NewResponse(&profilev1.LogoutResponse{}), nil
}

func (f *fakeProfile) Me(
	_ context.Context,
	req *connect.Request[profilev1.MeRequest],
) (*connect.Response[profilev1.MeResponse], error) {
	f.record(req.Header())

	if f.err != nil {
		return nil, f.err
	}

	return connect.NewResponse(&profilev1.MeResponse{Email: f.email}), nil
}

func (f *fakeProfile) record(h http.Header) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.auths = append(f.auths, h.Get("Authorization"))
}

func (f *fakeProfile) seenAuth() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.auths...)
}

func newProfileServer(t *testing.T, fake *fakeProfile) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.Handle(profilev1connect.NewProfileServiceHandler(fake))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func credentialsPathIn(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), ".elara", "credentials")
}

func testEnv(path string, client connect.HTTPClient) authEnv {
	return authEnv{
		credentialsPath: func() (string, error) { return path, nil },
		httpClient:      client,
		loginTimeout:    5 * time.Second,
	}
}

func TestRunLogout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		serverErr error
		loggedIn  bool
		wantErr   string
		wantOut   string
		wantCalls int
	}{
		{
			name:      "revokes the session and forgets it",
			loggedIn:  true,
			wantOut:   "Logged out of ",
			wantCalls: 1,
		},
		{
			name:      "session the server no longer knows still logs out",
			serverErr: connect.NewError(connect.CodeUnauthenticated, errors.New("session not found")),
			loggedIn:  true,
			wantOut:   "Logged out of ",
			wantCalls: 1,
		},
		{
			name:      "failed revoke still forgets the session but reports",
			serverErr: connect.NewError(connect.CodeInternal, errors.New("db failure")),
			loggedIn:  true,
			wantErr:   "did not revoke the session: internal: db failure",
			wantCalls: 1,
		},
		{
			name:    "not logged in",
			wantOut: "Not logged in.\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeProfile{err: tt.serverErr}
			srv := newProfileServer(t, fake)
			path := credentialsPathIn(t)

			if tt.loggedIn {
				require.NoError(t, credentials.Save(path, credentials.Credentials{Server: srv.URL, SessionID: "s-1"}))
			}

			var out, errOut bytes.Buffer

			err := runLogout(t.Context(), testEnv(path, srv.Client()), &out, &errOut)

			_, statErr := os.Stat(path)
			require.ErrorIs(t, statErr, os.ErrNotExist, "the credentials file is gone whatever the server said")

			calls := fake.seenAuth()
			assert.Len(t, calls, tt.wantCalls)

			for _, auth := range calls {
				assert.Equal(t, "Bearer s-1", auth)
			}

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Contains(t, out.String(), tt.wantOut)
			assert.Empty(t, errOut.String())
		})
	}
}

func TestRunStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		serverErr error
		loggedIn  bool
		errIs     error
		wantErr   string
	}{
		{
			name:     "prints the server and the user",
			loggedIn: true,
		},
		{
			name:      "server rejects the session",
			serverErr: connect.NewError(connect.CodeUnauthenticated, errors.New("session revoked")),
			loggedIn:  true,
			wantErr:   "rejected the session (run `elara auth login`): unauthenticated: session revoked",
		},
		{
			name:  "not logged in",
			errIs: credentials.ErrNotLoggedIn,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeProfile{err: tt.serverErr, email: "u@example.com"}
			srv := newProfileServer(t, fake)
			path := credentialsPathIn(t)

			if tt.loggedIn {
				require.NoError(t, credentials.Save(path, credentials.Credentials{Server: srv.URL, SessionID: "s-1"}))
			}

			var out, errOut bytes.Buffer

			err := runStatus(t.Context(), testEnv(path, srv.Client()), &out, &errOut)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Empty(t, fake.seenAuth())

				return
			}

			assert.Equal(t, []string{"Bearer s-1"}, fake.seenAuth())

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, "Logged in to "+srv.URL+" as u@example.com.\n", out.String())
		})
	}
}

// fakeAuth is the server side of ExchangeCLIAuthCode.
type fakeAuth struct {
	authv1connect.UnimplementedAuthServiceHandler

	expiresAt time.Time
}

func (f *fakeAuth) ExchangeCLIAuthCode(
	_ context.Context,
	req *connect.Request[authv1.ExchangeCLIAuthCodeRequest],
) (*connect.Response[authv1.ExchangeCLIAuthCodeResponse], error) {
	if req.Msg.GetCode() != "code-1" || req.Msg.GetCodeVerifier() == "" || req.Msg.GetRedirectUri() == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid credential"))
	}

	return connect.NewResponse(&authv1.ExchangeCLIAuthCodeResponse{
		SessionId: "s-new",
		Email:     "u@example.com",
		ExpiresAt: timestamppb.New(f.expiresAt),
	}), nil
}

func TestRunLogin(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.Handle(authv1connect.NewAuthServiceHandler(&fakeAuth{expiresAt: time.Now().Add(time.Hour)}))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	path := credentialsPathIn(t)
	browserDone := make(chan browserResult, 1)

	env := testEnv(path, srv.Client())
	env.openBrowser = func(raw string) error {
		consent, err := url.Parse(raw)
		if err != nil {
			return err
		}

		q := consent.Query()
		callback := q.Get("redirect_uri") + "?" + url.Values{"code": {"code-1"}, "state": {q.Get("state")}}.Encode()

		go func() { browserDone <- followCallback(t.Context(), callback) }()

		return nil
	}

	var out bytes.Buffer

	err := runLogin(t.Context(), env, srv.URL, &out)

	require.NoError(t, err)

	browser := <-browserDone
	require.NoError(t, browser.err)
	assert.Equal(t, http.StatusOK, browser.status)
	assert.Contains(t, out.String(), "Logged in to "+srv.URL+" as u@example.com.")

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	creds, insecure, err := credentials.Load(path)
	require.NoError(t, err)
	assert.False(t, insecure)
	assert.Equal(t, credentials.Credentials{Server: srv.URL, SessionID: "s-new"}, creds)
}

// browserResult is what the simulated browser got back from the listener.
type browserResult struct {
	status int
	err    error
}

// followCallback is the browser following the redirect back to the CLI. It
// runs off the test goroutine, so it returns failures instead of asserting.
func followCallback(ctx context.Context, callback string) browserResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, callback, http.NoBody)
	if err != nil {
		return browserResult{err: err}
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return browserResult{err: err}
	}

	_ = resp.Body.Close()

	return browserResult{status: resp.StatusCode}
}
