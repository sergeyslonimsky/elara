package profile

import (
	"context"
	"fmt"
	"log/slog"

	"connectrpc.com/connect"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	v2 "github.com/sergeyslonimsky/elara/internal/handler/v2"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/permission"
	sessions_handler "github.com/sergeyslonimsky/elara/internal/handler/v2/sessions"
	profilev1 "github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1"
	"github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
	profileuc "github.com/sergeyslonimsky/elara/internal/usecase/profile"
)

//go:generate mockgen -destination=mocks/handler_mock.go -package=profile_mock -source=handler.go

type (
	usecase interface {
		Me(ctx context.Context) (*profileuc.MeResult, error)
		ChangePassword(ctx context.Context, params profileuc.ChangePasswordParams) (*domain.Session, error)
		Logout(ctx context.Context, sessionID, revokedBy string) error
	}

	cliLogin interface {
		Authorize(ctx context.Context, in clilogin.AuthorizeInput) (string, error)
	}
)

// Handler implements profilev1connect.ProfileServiceHandler.
type Handler struct {
	uc           usecase
	cli          cliLogin
	authType     domain.AuthType
	secureCookie bool
}

// Option configures optional parts of the Handler.
type Option func(*Handler)

// WithCLILogin enables CreateCLIAuthCode. Without it the RPC reports the
// feature as unavailable.
func WithCLILogin(cli cliLogin) Option {
	return func(h *Handler) {
		h.cli = cli
	}
}

// New returns a new Handler wired with profile use cases.
func New(
	uc usecase,
	authType domain.AuthType,
	secureCookie bool,
	opts ...Option,
) *Handler {
	h := &Handler{
		uc:           uc,
		authType:     authType,
		secureCookie: secureCookie,
	}

	for _, opt := range opts {
		opt(h)
	}

	return h
}

func (h *Handler) Me(
	ctx context.Context,
	_ *connect.Request[profilev1.MeRequest],
) (*connect.Response[profilev1.MeResponse], error) {
	result, err := h.uc.Me(ctx)
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	user, _ := authctx.UserFromContext(ctx)

	var passwordChangeRequired bool
	if user != nil {
		passwordChangeRequired = user.PasswordChangeRequired
	}

	return connect.NewResponse(&profilev1.MeResponse{
		Email:                  result.Email,
		Name:                   result.Name,
		PasswordChangeRequired: passwordChangeRequired,
		Permissions:            permission.AssignmentsToProto(result.Permissions),
	}), nil
}

func (h *Handler) ChangePassword(
	ctx context.Context,
	req *connect.Request[profilev1.ChangePasswordRequest],
) (*connect.Response[profilev1.ChangePasswordResponse], error) {
	if h.authType != domain.AuthTypeBasicAuth {
		return nil, connect.NewError(
			connect.CodeInvalidArgument,
			fmt.Errorf(
				"change password is not available: auth type is %s: %w",
				h.authType,
				domain.ErrFeatureNotAvailable,
			),
		)
	}

	sess, err := h.uc.ChangePassword(ctx, profileuc.ChangePasswordParams{
		CurrentPassword: req.Msg.GetCurrentPassword(),
		NewPassword:     req.Msg.GetNewPassword(),
		IP:              v2.ClientIP(req.Header(), req.Peer().Addr),
		UserAgent:       req.Header().Get("User-Agent"),
	})
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	resp := connect.NewResponse(&profilev1.ChangePasswordResponse{})
	sessions_handler.SetSessionCookie(resp.Header(), sess.ID, sess.ExpiresAt, h.secureCookie)

	return resp, nil
}

func (h *Handler) Logout(
	ctx context.Context,
	req *connect.Request[profilev1.LogoutRequest],
) (*connect.Response[profilev1.LogoutResponse], error) {
	sess, ok := authctx.SessionFromContext(ctx)
	if ok {
		user, _ := authctx.UserFromContext(ctx)

		revokedBy := ""
		if user != nil {
			revokedBy = user.Email
		}

		// Logout MUST NOT fail the client response — clearing the cookie
		// below is the user-visible side of "I logged out" — but any
		// server-side revoke failure (bbolt write fail, audit append
		// fail) leaves the session row alive after the cookie is gone.
		// Surface those failures to operators via slog so the discrepancy
		// is observable instead of silently dropped.
		if err := h.uc.Logout(ctx, sess.ID, revokedBy); err != nil {
			slog.WarnContext(ctx, "logout revoke failed", "session_id", sess.ID, "err", err)
		}
	}

	resp := connect.NewResponse(&profilev1.LogoutResponse{})
	sessions_handler.ClearSessionCookie(resp.Header(), h.secureCookie)

	return resp, nil
}

// CreateCLIAuthCode approves a CLI login for the caller. It needs no
// authz.Require* call: it grants nothing beyond the caller's own identity,
// the same identity a fresh login would. It must, however, have one.
func (h *Handler) CreateCLIAuthCode(
	ctx context.Context,
	req *connect.Request[profilev1.CreateCLIAuthCodeRequest],
) (*connect.Response[profilev1.CreateCLIAuthCodeResponse], error) {
	if h.cli == nil {
		return nil, connect.NewError(
			connect.CodeUnimplemented,
			fmt.Errorf("cli login is not available: %w", domain.ErrFeatureNotAvailable),
		)
	}

	user, ok := authctx.UserFromContext(ctx)
	if !ok || user == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, domain.ErrUnauthorized)
	}

	code, err := h.cli.Authorize(ctx, clilogin.AuthorizeInput{
		UserID:      user.ID,
		Challenge:   req.Msg.GetCodeChallenge(),
		RedirectURI: req.Msg.GetRedirectUri(),
	})
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&profilev1.CreateCLIAuthCodeResponse{Code: code}), nil
}
