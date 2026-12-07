package etcdv3

//go:generate mockgen -destination=mocks/auth_read_mock.go -package=etcdv3_mock -source=auth_read.go

import (
	"context"
	"errors"
	"log/slog"

	"go.etcd.io/etcd/api/v3/authpb"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/etcdauth"
)

// authView describes Elara's users, groups and permissions in etcd's terms:
// users by email, roles as groups, key permissions per namespace.
type authView interface {
	ListUsers(ctx context.Context) ([]string, error)
	UserRoles(ctx context.Context, name string) ([]string, error)
	ListRoles(ctx context.Context) ([]string, error)
	RolePermissions(ctx context.Context, name string) ([]etcdauth.RolePermission, error)
}

// WithAuthView serves the read-only user and role RPCs from view, each
// authorized by the server's Authorizer first. Without it — or with a nil
// view — they stay Unimplemented.
func WithAuthView(view authView) AuthServerOption {
	return func(s *AuthServer) {
		if view == nil {
			return
		}

		s.view = view
	}
}

// UserList lists every user by email.
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (s *AuthServer) UserList(
	ctx context.Context,
	req *etcdserverpb.AuthUserListRequest,
) (*etcdserverpb.AuthUserListResponse, error) {
	if s.view == nil {
		return s.UnimplementedAuthServer.UserList(ctx, req)
	}

	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpAuthUserList); err != nil {
		return nil, err
	}

	users, err := s.view.ListUsers(ctx)
	if err != nil {
		return nil, authReadFailed(ctx, err)
	}

	return &etcdserverpb.AuthUserListResponse{Header: s.readHeader(ctx), Users: users}, nil
}

// UserGet returns the roles (groups) of the user named by email.
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (s *AuthServer) UserGet(
	ctx context.Context,
	req *etcdserverpb.AuthUserGetRequest,
) (*etcdserverpb.AuthUserGetResponse, error) {
	if s.view == nil {
		return s.UnimplementedAuthServer.UserGet(ctx, req)
	}

	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpAuthUserGet); err != nil {
		return nil, err
	}

	if req.GetName() == "" {
		return nil, rpctypes.ErrGRPCUserEmpty
	}

	roles, err := s.view.UserRoles(ctx, req.GetName())
	if errors.Is(err, domain.ErrNotFound) {
		return nil, rpctypes.ErrGRPCUserNotFound
	}

	if err != nil {
		return nil, authReadFailed(ctx, err)
	}

	return &etcdserverpb.AuthUserGetResponse{Header: s.readHeader(ctx), Roles: roles}, nil
}

// RoleList lists every role (group) by name.
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (s *AuthServer) RoleList(
	ctx context.Context,
	req *etcdserverpb.AuthRoleListRequest,
) (*etcdserverpb.AuthRoleListResponse, error) {
	if s.view == nil {
		return s.UnimplementedAuthServer.RoleList(ctx, req)
	}

	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpAuthRoleList); err != nil {
		return nil, err
	}

	roles, err := s.view.ListRoles(ctx)
	if err != nil {
		return nil, authReadFailed(ctx, err)
	}

	return &etcdserverpb.AuthRoleListResponse{Header: s.readHeader(ctx), Roles: roles}, nil
}

// RoleGet returns the key permissions of a role (group).
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (s *AuthServer) RoleGet(
	ctx context.Context,
	req *etcdserverpb.AuthRoleGetRequest,
) (*etcdserverpb.AuthRoleGetResponse, error) {
	if s.view == nil {
		return s.UnimplementedAuthServer.RoleGet(ctx, req)
	}

	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpAuthRoleGet); err != nil {
		return nil, err
	}

	if req.GetRole() == "" {
		return nil, rpctypes.ErrGRPCRoleEmpty
	}

	perms, err := s.view.RolePermissions(ctx, req.GetRole())
	if errors.Is(err, domain.ErrNotFound) {
		return nil, rpctypes.ErrGRPCRoleNotFound
	}

	if err != nil {
		return nil, authReadFailed(ctx, err)
	}

	out := make([]*authpb.Permission, 0, len(perms))
	for _, p := range perms {
		out = append(out, permissionToProto(p))
	}

	return &etcdserverpb.AuthRoleGetResponse{Header: s.readHeader(ctx), Perm: out}, nil
}

// permissionToProto turns a role permission into etcd's key range form: a
// namespace is the prefix "/<ns>/" (range end "/<ns>0", as etcdctl --prefix
// computes it); every namespace is the whole key space, etcd's "\x00" from-key
// range.
func permissionToProto(p etcdauth.RolePermission) *authpb.Permission {
	perm := &authpb.Permission{PermType: authpb.READ}
	if p.Write {
		perm.PermType = authpb.READWRITE
	}

	if p.AllNamespaces {
		perm.Key = []byte{0}
		perm.RangeEnd = []byte{0}

		return perm
	}

	perm.Key, perm.RangeEnd = domain.NamespacePrefix(p.Namespace)

	return perm
}

// readHeader is a read RPC's response header at the current store revision,
// as etcd answers it. A failure to read the revision is not worth failing the
// RPC over: the header's revision is informational here.
func (s *AuthServer) readHeader(ctx context.Context) *etcdserverpb.ResponseHeader {
	rev, _ := s.revision.CurrentRevisionValue(ctx)

	return newHeader(rev)
}

// authReadFailed logs a failure to read the access model and answers a fixed
// Internal error, never the cause.
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func authReadFailed(ctx context.Context, err error) error {
	slog.ErrorContext(ctx, "etcd auth read failed", "error", err)

	return status.Error(codes.Internal, "etcdserver: auth read failed")
}
