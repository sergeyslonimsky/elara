package etcdv3_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/authpb"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	etcdv3_mock "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/etcdauth"
)

// authReadRPC calls one of the read-only Auth RPCs.
type authReadRPC func(ctx context.Context, s *etcdv3.AuthServer) (proto.Message, error)

func userList(ctx context.Context, s *etcdv3.AuthServer) (proto.Message, error) {
	return s.UserList(ctx, &etcdserverpb.AuthUserListRequest{})
}

func userGet(name string) authReadRPC {
	return func(ctx context.Context, s *etcdv3.AuthServer) (proto.Message, error) {
		return s.UserGet(ctx, &etcdserverpb.AuthUserGetRequest{Name: name})
	}
}

func roleList(ctx context.Context, s *etcdv3.AuthServer) (proto.Message, error) {
	return s.RoleList(ctx, &etcdserverpb.AuthRoleListRequest{})
}

func roleGet(role string) authReadRPC {
	return func(ctx context.Context, s *etcdv3.AuthServer) (proto.Message, error) {
		return s.RoleGet(ctx, &etcdserverpb.AuthRoleGetRequest{Role: role})
	}
}

func TestAuthServer_ReadRPCsWithoutView(t *testing.T) {
	t.Parallel()

	rpcs := []struct {
		name string
		call authReadRPC
	}{
		{name: "UserList", call: userList},
		{name: "UserGet", call: userGet("alice@example.com")},
		{name: "RoleList", call: roleList},
		{name: "RoleGet", call: roleGet("devs")},
	}

	options := []struct {
		name string
		opts []etcdv3.AuthServerOption
	}{
		{
			name: "no auth view",
			opts: nil,
		},
		{
			name: "nil view",
			opts: []etcdv3.AuthServerOption{etcdv3.WithAuthView(nil)},
		},
	}

	for _, opt := range options {
		for _, rpc := range rpcs {
			t.Run(opt.name+"/"+rpc.name, func(t *testing.T) {
				t.Parallel()

				authz := &recordingAuthz{}
				s := etcdv3.NewAuthServer(nil, nil, authz, true, opt.opts...)

				_, err := rpc.call(seamCtx(t), s)

				assert.Equal(t, codes.Unimplemented, status.Code(err))
				assert.Empty(t, authz.snapshot(), "an unserved RPC asks nothing")
			})
		}
	}
}

func TestAuthServer_ReadRPCs(t *testing.T) {
	t.Parallel()

	forbidden := fmt.Errorf("%w: requires a superadmin owner", domain.ErrForbidden)

	tests := []struct {
		name     string
		call     authReadRPC
		op       domain.EtcdOperation
		authzErr error
		// mockFunc sets the view's answers; a view with no expectation fails
		// the test when it is asked at all.
		mockFunc func(view *etcdv3_mock.MockauthView)
		errIs    error
		wantCode codes.Code
		want     proto.Message
	}{
		{
			name: "user list",
			call: userList,
			op:   domain.EtcdOpAuthUserList,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().ListUsers(gomock.Any()).Return([]string{"alice@example.com", "bob@example.com"}, nil)
			},
			want: &etcdserverpb.AuthUserListResponse{
				Users: []string{"alice@example.com", "bob@example.com"},
			},
		},
		{
			name:     "user list denied before the view is asked",
			call:     userList,
			op:       domain.EtcdOpAuthUserList,
			authzErr: forbidden,
			mockFunc: func(*etcdv3_mock.MockauthView) {},
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name: "user list failure is internal",
			call: userList,
			op:   domain.EtcdOpAuthUserList,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().ListUsers(gomock.Any()).Return(nil, errors.New("secret cause"))
			},
			wantCode: codes.Internal,
		},
		{
			name: "user get",
			call: userGet("alice@example.com"),
			op:   domain.EtcdOpAuthUserGet,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().UserRoles(gomock.Any(), "alice@example.com").Return([]string{"devs", "ops"}, nil)
			},
			want: &etcdserverpb.AuthUserGetResponse{Roles: []string{"devs", "ops"}},
		},
		{
			name:     "user get denied before the view is asked",
			call:     userGet("alice@example.com"),
			op:       domain.EtcdOpAuthUserGet,
			authzErr: forbidden,
			mockFunc: func(*etcdv3_mock.MockauthView) {},
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:     "user get denied before the name is checked",
			call:     userGet(""),
			op:       domain.EtcdOpAuthUserGet,
			authzErr: forbidden,
			mockFunc: func(*etcdv3_mock.MockauthView) {},
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:     "user get without a name",
			call:     userGet(""),
			op:       domain.EtcdOpAuthUserGet,
			mockFunc: func(*etcdv3_mock.MockauthView) {},
			errIs:    rpctypes.ErrGRPCUserEmpty,
		},
		{
			name: "user get of an unknown user",
			call: userGet("nobody@example.com"),
			op:   domain.EtcdOpAuthUserGet,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().UserRoles(gomock.Any(), "nobody@example.com").
					Return(nil, fmt.Errorf("etcd auth: user: %w", domain.ErrNotFound))
			},
			errIs: rpctypes.ErrGRPCUserNotFound,
		},
		{
			name: "user get failure is internal",
			call: userGet("alice@example.com"),
			op:   domain.EtcdOpAuthUserGet,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().UserRoles(gomock.Any(), "alice@example.com").Return(nil, errors.New("secret cause"))
			},
			wantCode: codes.Internal,
		},
		{
			name: "role list",
			call: roleList,
			op:   domain.EtcdOpAuthRoleList,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().ListRoles(gomock.Any()).Return([]string{"devs", "superadmin"}, nil)
			},
			want: &etcdserverpb.AuthRoleListResponse{Roles: []string{"devs", "superadmin"}},
		},
		{
			name:     "role list denied before the view is asked",
			call:     roleList,
			op:       domain.EtcdOpAuthRoleList,
			authzErr: forbidden,
			mockFunc: func(*etcdv3_mock.MockauthView) {},
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name: "role list failure is internal",
			call: roleList,
			op:   domain.EtcdOpAuthRoleList,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().ListRoles(gomock.Any()).Return(nil, errors.New("secret cause"))
			},
			wantCode: codes.Internal,
		},
		{
			name: "role get converts permissions to key ranges",
			call: roleGet("devs"),
			op:   domain.EtcdOpAuthRoleGet,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().RolePermissions(gomock.Any(), "devs").Return([]etcdauth.RolePermission{
					{AllNamespaces: true},
					{AllNamespaces: true, Write: true},
					{Namespace: "ns"},
					{Namespace: "prod", Write: true},
				}, nil)
			},
			want: &etcdserverpb.AuthRoleGetResponse{
				Perm: []*authpb.Permission{
					{PermType: authpb.READ, Key: []byte{0}, RangeEnd: []byte{0}},
					{PermType: authpb.READWRITE, Key: []byte{0}, RangeEnd: []byte{0}},
					{PermType: authpb.READ, Key: []byte("/ns/"), RangeEnd: []byte("/ns0")},
					{PermType: authpb.READWRITE, Key: []byte("/prod/"), RangeEnd: []byte("/prod0")},
				},
			},
		},
		{
			name: "role get of a role with no key permission",
			call: roleGet("devs"),
			op:   domain.EtcdOpAuthRoleGet,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().RolePermissions(gomock.Any(), "devs").Return(nil, nil)
			},
			want: &etcdserverpb.AuthRoleGetResponse{Perm: []*authpb.Permission{}},
		},
		{
			name:     "role get denied before the view is asked",
			call:     roleGet("devs"),
			op:       domain.EtcdOpAuthRoleGet,
			authzErr: forbidden,
			mockFunc: func(*etcdv3_mock.MockauthView) {},
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:     "role get without a role",
			call:     roleGet(""),
			op:       domain.EtcdOpAuthRoleGet,
			mockFunc: func(*etcdv3_mock.MockauthView) {},
			errIs:    rpctypes.ErrGRPCRoleEmpty,
		},
		{
			name: "role get of an unknown role",
			call: roleGet("ghosts"),
			op:   domain.EtcdOpAuthRoleGet,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().RolePermissions(gomock.Any(), "ghosts").
					Return(nil, fmt.Errorf("etcd auth: role: %w", domain.ErrNotFound))
			},
			errIs: rpctypes.ErrGRPCRoleNotFound,
		},
		{
			name: "role get failure is internal",
			call: roleGet("devs"),
			op:   domain.EtcdOpAuthRoleGet,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().RolePermissions(gomock.Any(), "devs").Return(nil, errors.New("secret cause"))
			},
			wantCode: codes.Internal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			view := etcdv3_mock.NewMockauthView(gomock.NewController(t))
			tt.mockFunc(view)

			authz := &recordingAuthz{err: tt.authzErr}
			s := etcdv3.NewAuthServer(nil, fakeRevisionRepo{rev: 42}, authz, true, etcdv3.WithAuthView(view))

			got, err := tt.call(seamCtx(t), s)

			// Every RPC asks the Authorizer exactly once, about its own
			// operation, before anything else.
			assert.Equal(t, []authzCall{operationCall(tt.op)}, authz.snapshot())

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			if tt.wantCode != codes.OK {
				require.Equal(t, tt.wantCode, status.Code(err))
				assert.NotContains(t, err.Error(), "secret cause", "the cause must not reach the client")

				return
			}
			require.NoError(t, err)
			assert.True(t, proto.Equal(tt.want, withoutHeader(t, got, 42)), "got %v, want %v", got, tt.want)
		})
	}
}

func TestAuthServer_ReadRPCsRevisionFailure(t *testing.T) {
	t.Parallel()

	// The header revision is informational: failing to read it still answers
	// the RPC, with revision 0 in the header.
	tests := []struct {
		name     string
		call     authReadRPC
		mockFunc func(view *etcdv3_mock.MockauthView)
		want     proto.Message
	}{
		{
			name: "user list",
			call: userList,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().ListUsers(gomock.Any()).Return([]string{"alice@example.com"}, nil)
			},
			want: &etcdserverpb.AuthUserListResponse{Users: []string{"alice@example.com"}},
		},
		{
			name: "user get",
			call: userGet("alice@example.com"),
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().UserRoles(gomock.Any(), "alice@example.com").Return([]string{"devs"}, nil)
			},
			want: &etcdserverpb.AuthUserGetResponse{Roles: []string{"devs"}},
		},
		{
			name: "role list",
			call: roleList,
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().ListRoles(gomock.Any()).Return([]string{"devs"}, nil)
			},
			want: &etcdserverpb.AuthRoleListResponse{Roles: []string{"devs"}},
		},
		{
			name: "role get",
			call: roleGet("devs"),
			mockFunc: func(view *etcdv3_mock.MockauthView) {
				view.EXPECT().RolePermissions(gomock.Any(), "devs").Return(nil, nil)
			},
			want: &etcdserverpb.AuthRoleGetResponse{Perm: []*authpb.Permission{}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			view := etcdv3_mock.NewMockauthView(ctrl)
			tt.mockFunc(view)

			revision := etcdv3_mock.NewMockMaintenanceRepo(ctrl)
			revision.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(0), errors.New("disk"))

			s := etcdv3.NewAuthServer(nil, revision, &recordingAuthz{}, true, etcdv3.WithAuthView(view))

			got, err := tt.call(seamCtx(t), s)

			require.NoError(t, err)
			assert.True(t, proto.Equal(tt.want, withoutHeader(t, got, 0)), "got %v, want %v", got, tt.want)
		})
	}
}

// withoutHeader checks that a response carries etcd's header at revision and
// returns a copy without it, so the rest of the response compares as data.
func withoutHeader(t *testing.T, msg proto.Message, revision int64) proto.Message {
	t.Helper()

	out := proto.Clone(msg)
	m := out.ProtoReflect()
	fd := m.Descriptor().Fields().ByName("header")
	require.NotNil(t, fd, "response without a header field")
	require.True(t, m.Has(fd), "response without a header")

	header, ok := m.Get(fd).Message().Interface().(*etcdserverpb.ResponseHeader)
	require.True(t, ok)
	assert.Equal(t, revision, header.GetRevision())
	assert.NotZero(t, header.GetClusterId())

	m.Clear(fd)

	return out
}
