// Package login runs the elara CLI's browser login: a loopback redirect with
// PKCE (RFC 8252 + RFC 7636). The CLI listens on 127.0.0.1, sends the user's
// browser to the server's consent page, receives a one-time code on the
// listener and trades it, with the PKCE verifier, for a CLI session.
package login

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/sergeyslonimsky/elara/internal/domain"
	authv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1"
)

//go:generate mockgen -destination=mocks/flow_mock.go -package=login_mock -source=flow.go

const (
	// DefaultTimeout is how long the CLI waits for the browser.
	DefaultTimeout = 5 * time.Minute

	consentPath       = "/auth/cli"
	verifierBytes     = 32
	stateBytes        = 16
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 5 * time.Second
)

var (
	// ErrDenied is the user pressing Deny on the consent page.
	ErrDenied = errors.New("login was denied in the browser")
	// ErrStateMismatch is a callback that this login did not start.
	ErrStateMismatch = errors.New("login callback carried an unexpected state")
	// ErrTimeout is the browser not coming back within Flow.Timeout.
	ErrTimeout = errors.New("login timed out waiting for the browser")

	errServerScheme  = errors.New("server url scheme must be http or https")
	errBrowserFailed = errors.New("login failed in the browser")
	errNoCode        = errors.New("login callback carried no code")
)

type exchanger interface {
	ExchangeCLIAuthCode(
		ctx context.Context,
		req *connect.Request[authv1.ExchangeCLIAuthCodeRequest],
	) (*connect.Response[authv1.ExchangeCLIAuthCodeResponse], error)
}

// Result is the session the server opened for the CLI.
type Result struct {
	SessionID string
	Email     string
	ExpiresAt time.Time
}

// Flow is one configured browser login.
type Flow struct {
	// Server is the base URL of the Elara web UI and ConnectRPC API.
	Server string
	// Exchanger is the AuthService client for Server.
	Exchanger exchanger
	// OpenBrowser opens a URL; nil, or an error, leaves the printed URL as
	// the only way in (headless machines, SSH sessions).
	OpenBrowser func(url string) error
	// Out receives the instructions for the user.
	Out io.Writer
	// Timeout bounds the wait for the browser; zero means DefaultTimeout.
	Timeout time.Duration
}

type callbackResult struct {
	code string
	err  error
}

// Run performs the login and returns the new session. Cancelling ctx (Ctrl-C)
// stops the wait and closes the listener.
func (f Flow) Run(ctx context.Context) (Result, error) {
	verifier, err := randomString(verifierBytes)
	if err != nil {
		return Result{}, err
	}

	state, err := randomString(stateBytes)
	if err != nil {
		return Result{}, err
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return Result{}, fmt.Errorf("listen on loopback: %w", err)
	}

	port := listener.Addr().(*net.TCPAddr).Port //nolint:forcetypeassert // tcp listener
	redirectURI := "http://127.0.0.1:" + strconv.Itoa(port) + domain.CLICallbackPath

	results := make(chan callbackResult, 1)
	srv := &http.Server{
		Handler:           callbackHandler(state, results),
		ReadHeaderTimeout: readHeaderTimeout,
	}

	go func() { _ = srv.Serve(listener) }()

	defer shutdown(ctx, srv)

	consentURL, err := f.consentURL(domain.PKCEChallengeS256(verifier), state, redirectURI)
	if err != nil {
		return Result{}, err
	}

	f.announce(consentURL)

	code, err := f.wait(ctx, results)
	if err != nil {
		return Result{}, err
	}

	return f.exchange(ctx, code, verifier, redirectURI)
}

func (f Flow) consentURL(challenge, state, redirectURI string) (string, error) {
	base, err := url.Parse(strings.TrimRight(f.Server, "/") + consentPath)
	if err != nil {
		return "", fmt.Errorf("server url: %w", err)
	}

	if base.Scheme != "http" && base.Scheme != "https" {
		return "", fmt.Errorf("server url %q: %w", f.Server, errServerScheme)
	}

	query := url.Values{}
	query.Set("challenge", challenge)
	query.Set("state", state)
	query.Set("redirect_uri", redirectURI)
	base.RawQuery = query.Encode()

	return base.String(), nil
}

func (f Flow) announce(consentURL string) {
	out := f.Out
	if out == nil {
		out = io.Discard
	}

	_, _ = fmt.Fprintf(out,
		"Opening the browser to approve this login. If it does not open, visit:\n\n  %s\n\n", consentURL)

	if f.OpenBrowser != nil {
		if err := f.OpenBrowser(consentURL); err != nil {
			_, _ = fmt.Fprintf(out, "Could not open a browser (%v); open the URL above yourself.\n", err)
		}
	}

	_, _ = fmt.Fprintln(out, "Waiting for the approval in the browser (Ctrl-C to cancel)...")
}

func (f Flow) wait(ctx context.Context, results <-chan callbackResult) (string, error) {
	timeout := f.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return "", fmt.Errorf("login cancelled: %w", ctx.Err())
	case <-timer.C:
		return "", fmt.Errorf("after %s: %w", timeout, ErrTimeout)
	case res := <-results:
		return res.code, res.err
	}
}

func (f Flow) exchange(ctx context.Context, code, verifier, redirectURI string) (Result, error) {
	resp, err := f.Exchanger.ExchangeCLIAuthCode(ctx, connect.NewRequest(&authv1.ExchangeCLIAuthCodeRequest{
		Code:         code,
		CodeVerifier: verifier,
		RedirectUri:  redirectURI,
	}))
	if err != nil {
		return Result{}, fmt.Errorf("exchange login code: %w", err)
	}

	return Result{
		SessionID: resp.Msg.GetSessionId(),
		Email:     resp.Msg.GetEmail(),
		ExpiresAt: resp.Msg.GetExpiresAt().AsTime(),
	}, nil
}

// callbackHandler answers the browser and hands the outcome of the first
// callback to results; later requests get a 404 page and change nothing.
func callbackHandler(state string, results chan<- callbackResult) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+domain.CLICallbackPath, func(w http.ResponseWriter, r *http.Request) {
		res := parseCallback(r.URL.Query(), state)

		select {
		case results <- res:
		default:
			http.NotFound(w, r)

			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")

		if res.err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, page("Login failed", "Return to your terminal for details."))

			return
		}

		_, _ = io.WriteString(w, page("Login approved", "You can close this tab and return to your terminal."))
	})

	return mux
}

func parseCallback(query url.Values, state string) callbackResult {
	if query.Get("state") != state {
		return callbackResult{err: ErrStateMismatch}
	}

	if e := query.Get("error"); e != "" {
		if e == "access_denied" {
			return callbackResult{err: ErrDenied}
		}

		return callbackResult{err: fmt.Errorf("%w: %s", errBrowserFailed, e)}
	}

	code := query.Get("code")
	if code == "" {
		return callbackResult{err: errNoCode}
	}

	return callbackResult{code: code}
}

func page(title, message string) string {
	return "<!doctype html><html><head><meta charset=\"utf-8\"><title>elara: " + title +
		"</title></head><body style=\"font-family:sans-serif;margin:4rem auto;max-width:32rem\"><h1>" +
		title + "</h1><p>" + message + "</p></body></html>"
}

// shutdown closes the listener even when ctx was cancelled: Ctrl-C must not
// leave the port open.
func shutdown(ctx context.Context, srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()

	_ = srv.Shutdown(ctx)
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}
