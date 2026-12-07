package etcdv3

//go:generate mockgen -destination=mocks/auth_server_mock.go -package=etcdv3_mock -source=auth_server.go

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3/internal/grpcpeer"
)

type tokenAuthenticator interface {
	Authenticate(ctx context.Context, username, password string) (*domain.Token, error)
}

// patLogin checks a user name and personal access token pair.
type patLogin interface {
	Login(ctx context.Context, name, secret, ip string) error
}

// AuthServer implements the piece of etcd's Auth service a client needs to
// log in — Authenticate — and, with WithAuthView, the read-only user and role
// RPCs (UserList, UserGet, RoleList, RoleGet). etcd's own user/role
// management (UserAdd, RoleGrantPermission, AuthEnable, …) stays
// Unimplemented — Elara's RBAC is managed through the UI and ConnectRPC API.
//
// Two credentials log in here, told apart by the password's prefix alone —
// never by the user name:
//   - a service token (elara_…): the user name is the token's Username;
//   - a personal access token (elp_…): the user name is the owner's email.
//
// The returned auth token is the password itself: the client already holds
// it, and the interceptor re-validates it on every request, so a revoked
// credential stops working immediately without any server-side session state.
type AuthServer struct {
	etcdserverpb.UnimplementedAuthServer

	tokens   tokenAuthenticator
	revision MaintenanceRepo
	authz    Authorizer
	pats     patLogin
	view     authView
	enabled  bool
}

type AuthServerOption func(*AuthServer)

// WithPATLogin lets personal access tokens log in. Without it an elp_
// password fails like any wrong password.
func WithPATLogin(pats patLogin) AuthServerOption {
	return func(s *AuthServer) {
		s.pats = pats
	}
}

// NewAuthServer returns an AuthServer. With enabled=false Authenticate
// answers ErrGRPCAuthNotEnabled, which clientv3 treats as "proceed without a
// token" — a client configured with credentials still connects. authz
// authorizes the read RPCs; revision stamps their response headers with the
// current store revision, as etcd does.
func NewAuthServer(
	tokens tokenAuthenticator,
	revision MaintenanceRepo,
	authz Authorizer,
	enabled bool,
	opts ...AuthServerOption,
) *AuthServer {
	s := &AuthServer{tokens: tokens, revision: revision, authz: authz, enabled: enabled}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (s *AuthServer) Authenticate(
	ctx context.Context,
	req *etcdserverpb.AuthenticateRequest,
) (*etcdserverpb.AuthenticateResponse, error) {
	if !s.enabled {
		return nil, rpctypes.ErrGRPCAuthNotEnabled
	}

	if req.GetName() == "" {
		return nil, rpctypes.ErrGRPCUserEmpty
	}

	if err := s.check(ctx, req.GetName(), req.GetPassword()); err != nil {
		if errors.Is(err, domain.ErrInvalidCredential) {
			slog.InfoContext(ctx, "etcd authenticate rejected", "user", req.GetName(), "reason", err)

			return nil, rpctypes.ErrGRPCAuthFailed
		}

		slog.ErrorContext(ctx, "etcd authenticate failed", "user", req.GetName(), "err", err)

		return nil, status.Error(codes.Internal, "authenticate failed")
	}

	return &etcdserverpb.AuthenticateResponse{
		Header: newHeader(0),
		Token:  req.GetPassword(),
	}, nil
}

// check routes the credential by the password's prefix. A credential failure
// wraps domain.ErrInvalidCredential.
func (s *AuthServer) check(ctx context.Context, name, password string) error {
	if !domain.IsPATSecret(password) {
		_, err := s.tokens.Authenticate(ctx, name, password)

		return err
	}

	if s.pats == nil {
		return fmt.Errorf("personal access tokens are disabled: %w", domain.ErrInvalidCredential)
	}

	return s.pats.Login(ctx, name, password, grpcpeer.Host(ctx))
}
