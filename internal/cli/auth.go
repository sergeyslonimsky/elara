package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	"github.com/sergeyslonimsky/elara/internal/cli/credentials"
	"github.com/sergeyslonimsky/elara/internal/cli/login"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1/authv1connect"
	profilev1 "github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1/profilev1connect"
)

const (
	defaultServer = "http://localhost:8080"
	serverEnv     = "ELARA_SERVER"
	rpcTimeout    = 30 * time.Second
)

// authEnv is what the auth commands touch outside the process; tests swap it.
type authEnv struct {
	credentialsPath func() (string, error)
	httpClient      connect.HTTPClient
	openBrowser     func(url string) error
	loginTimeout    time.Duration
}

func defaultAuthEnv() authEnv {
	return authEnv{
		credentialsPath: credentials.DefaultPath,
		httpClient:      &http.Client{Timeout: rpcTimeout},
		openBrowser:     openBrowser,
		loginTimeout:    login.DefaultTimeout,
	}
}

func newAuthCmd(env authEnv) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Log the elara CLI in to an Elara server, or out of it",
		Long: "The elara CLI authenticates to the ConnectRPC API with a CLI session: " +
			"`elara auth login` opens the browser, you approve the login there, and the " +
			"session (valid 30 days) is stored in ~/.elara/credentials. It is listed, and " +
			"can be revoked, under Sessions in your profile.\n\n" +
			"Personal access tokens are a different credential, for etcdctl and scripts on " +
			"the etcd port; the ConnectRPC API does not accept them.",
	}

	cmd.AddCommand(newLoginCmd(env), newLogoutCmd(env), newStatusCmd(env))

	for _, sub := range cmd.Commands() {
		sub.RunE = reportErrors(sub.RunE)
	}

	return cmd
}

// reportErrors prints a client command's error for the person at the
// terminal; main would otherwise log it as a server failure.
func reportErrors(run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		err := run(cmd, args)
		if err == nil {
			return nil
		}

		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "elara: %v\n", err)

		return fmt.Errorf("%w: %w", ErrReported, err)
	}
}

func newLoginCmd(env authEnv) *cobra.Command {
	var server string

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in through the browser",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			return runLogin(ctx, env, resolveServer(env, server), cmd.OutOrStdout())
		},
	}

	cmd.Flags().StringVar(&server, "server", "",
		"Elara server URL (default: $"+serverEnv+", the server of the current login, or "+defaultServer+")")

	return cmd
}

func newLogoutCmd(env authEnv) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Revoke the CLI session and forget it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLogout(cmd.Context(), env, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

func newStatusCmd(env authEnv) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the server and the user the CLI is logged in as",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStatus(cmd.Context(), env, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

func runLogin(ctx context.Context, env authEnv, server string, out io.Writer) error {
	path, err := env.credentialsPath()
	if err != nil {
		return err
	}

	res, err := login.Flow{
		Server:      server,
		Exchanger:   authv1connect.NewAuthServiceClient(env.httpClient, server),
		OpenBrowser: env.openBrowser,
		Out:         out,
		Timeout:     env.loginTimeout,
	}.Run(ctx)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}

	if err := credentials.Save(path, credentials.Credentials{Server: server, SessionID: res.SessionID}); err != nil {
		return fmt.Errorf("login: %w", err)
	}

	_, err = fmt.Fprintf(out, "Logged in to %s as %s. The session expires %s.\n",
		server, res.Email, res.ExpiresAt.Format(time.RFC1123))
	if err != nil {
		return fmt.Errorf("login: write output: %w", err)
	}

	return nil
}

// runLogout forgets the local credentials whatever the server says: a user
// who asked to log out must not keep a usable session on disk because the
// server was unreachable. A failed revoke is still reported.
func runLogout(ctx context.Context, env authEnv, out, errOut io.Writer) error {
	path, err := env.credentialsPath()
	if err != nil {
		return err
	}

	creds, insecure, err := credentials.Load(path)
	if errors.Is(err, credentials.ErrNotLoggedIn) {
		_, _ = fmt.Fprintln(out, "Not logged in.")

		return nil
	}

	if err != nil {
		return fmt.Errorf("logout: %w", err)
	}

	warnInsecure(errOut, path, insecure)

	_, revokeErr := profileClient(env, creds).Logout(ctx, connect.NewRequest(&profilev1.LogoutRequest{}))
	if connect.CodeOf(revokeErr) == connect.CodeUnauthenticated {
		// The server no longer knows the session: it is as revoked as it gets.
		revokeErr = nil
	}

	if err := credentials.Remove(path); err != nil {
		return fmt.Errorf("logout: %w", errors.Join(err, revokeErr))
	}

	if revokeErr != nil {
		return fmt.Errorf("logout: removed %s, but %s did not revoke the session: %w", path, creds.Server, revokeErr)
	}

	_, _ = fmt.Fprintf(out, "Logged out of %s.\n", creds.Server)

	return nil
}

func runStatus(ctx context.Context, env authEnv, out, errOut io.Writer) error {
	path, err := env.credentialsPath()
	if err != nil {
		return err
	}

	creds, insecure, err := credentials.Load(path)
	if err != nil {
		return fmt.Errorf("status: %w", err)
	}

	warnInsecure(errOut, path, insecure)

	me, err := profileClient(env, creds).Me(ctx, connect.NewRequest(&profilev1.MeRequest{}))
	if err != nil {
		return fmt.Errorf("status: %s rejected the session (run `elara auth login`): %w", creds.Server, err)
	}

	_, err = fmt.Fprintf(out, "Logged in to %s as %s.\n", creds.Server, me.Msg.GetEmail())
	if err != nil {
		return fmt.Errorf("status: write output: %w", err)
	}

	return nil
}

func resolveServer(env authEnv, flag string) string {
	server := flag
	if server == "" {
		server = os.Getenv(serverEnv)
	}

	if server == "" {
		if path, err := env.credentialsPath(); err == nil {
			if creds, _, err := credentials.Load(path); err == nil {
				server = creds.Server
			}
		}
	}

	if server == "" {
		server = defaultServer
	}

	return strings.TrimRight(server, "/")
}

//nolint:ireturn // the generated client's concrete type is unexported
func profileClient(env authEnv, creds credentials.Credentials) profilev1connect.ProfileServiceClient {
	return profilev1connect.NewProfileServiceClient(
		env.httpClient,
		creds.Server,
		connect.WithInterceptors(bearer(creds.SessionID)),
	)
}

// bearer sends the CLI session the way the auth interceptor expects it.
func bearer(sessionID string) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set("Authorization", "Bearer "+sessionID)

			return next(ctx, req)
		}
	}
}

func warnInsecure(errOut io.Writer, path string, insecure bool) {
	if insecure {
		_, _ = fmt.Fprintf(errOut,
			"warning: %s is accessible by other users; it holds a session token. Run: chmod 600 %s\n", path, path)
	}
}
