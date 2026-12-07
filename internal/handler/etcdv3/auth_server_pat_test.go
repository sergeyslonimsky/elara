package etcdv3_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	etcdv3_mock "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
)

// The password's prefix alone routes a login: elp_ goes to the PAT login with
// the user name as sent, elara_ to the service tokens, and the two never meet.
func TestAuthServer_Authenticate_PersonalAccessToken(t *testing.T) {
	t.Parallel()

	const (
		email     = "alice@example.com"
		patSecret = "elp_secret"
	)

	principal := domain.PATPrincipal(domain.PATGrant{PATID: "p1", OwnerID: "owner-1", OwnerEmail: email})

	withPeer := func(ctx context.Context) context.Context {
		return peer.NewContext(ctx, &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP("10.0.0.5"), Port: 4321}})
	}

	type deps struct {
		tokens *etcdv3_mock.MocktokenAuthenticator
		pats   *etcdv3_mock.MockpatLogin
	}

	tests := []struct {
		name string
		req  *etcdserverpb.AuthenticateRequest
		// mockFunc sets expectations and builds the server; a mock with no
		// expectation fails the test when it is called at all.
		mockFunc func(context.Context, deps) (*etcdv3.AuthServer, context.Context)
		errIs    error
		wantCode codes.Code
		want     string
	}{
		{
			name: "pat secret logs in through the pat login with the peer host",
			req:  &etcdserverpb.AuthenticateRequest{Name: email, Password: patSecret},
			mockFunc: func(ctx context.Context, d deps) (*etcdv3.AuthServer, context.Context) {
				ctx = withPeer(ctx)
				d.pats.EXPECT().Login(ctx, email, patSecret, "10.0.0.5").Return(principal, nil)

				return etcdv3.NewAuthServer(d.tokens, true, etcdv3.WithPATLogin(d.pats)), ctx
			},
			want: patSecret,
		},
		{
			name: "pat login without a peer passes an empty host",
			req:  &etcdserverpb.AuthenticateRequest{Name: email, Password: patSecret},
			mockFunc: func(ctx context.Context, d deps) (*etcdv3.AuthServer, context.Context) {
				d.pats.EXPECT().Login(ctx, email, patSecret, "").Return(principal, nil)

				return etcdv3.NewAuthServer(d.tokens, true, etcdv3.WithPATLogin(d.pats)), ctx
			},
			want: patSecret,
		},
		{
			name: "service token secret goes to the tokens even with pat login on",
			req:  &etcdserverpb.AuthenticateRequest{Name: email, Password: "elara_secret"},
			mockFunc: func(ctx context.Context, d deps) (*etcdv3.AuthServer, context.Context) {
				d.tokens.EXPECT().
					Authenticate(ctx, email, "elara_secret").
					Return(&domain.Token{ID: "t1", Username: email}, nil)

				return etcdv3.NewAuthServer(d.tokens, true, etcdv3.WithPATLogin(d.pats)), ctx
			},
			want: "elara_secret",
		},
		{
			name: "pat secret without pat login fails without asking the tokens",
			req:  &etcdserverpb.AuthenticateRequest{Name: email, Password: patSecret},
			mockFunc: func(ctx context.Context, d deps) (*etcdv3.AuthServer, context.Context) {
				return etcdv3.NewAuthServer(d.tokens, true), ctx
			},
			errIs: rpctypes.ErrGRPCAuthFailed,
		},
		{
			name: "rejected pat login maps to auth failed",
			req:  &etcdserverpb.AuthenticateRequest{Name: "bob@example.com", Password: patSecret},
			mockFunc: func(ctx context.Context, d deps) (*etcdv3.AuthServer, context.Context) {
				d.pats.EXPECT().
					Login(ctx, "bob@example.com", patSecret, "").
					Return(nil, fmt.Errorf("pat login p1: user name is not the owner's email: %w", domain.ErrInvalidToken))

				return etcdv3.NewAuthServer(d.tokens, true, etcdv3.WithPATLogin(d.pats)), ctx
			},
			errIs: rpctypes.ErrGRPCAuthFailed,
		},
		{
			name: "pat login infrastructure failure maps to internal",
			req:  &etcdserverpb.AuthenticateRequest{Name: email, Password: patSecret},
			mockFunc: func(ctx context.Context, d deps) (*etcdv3.AuthServer, context.Context) {
				d.pats.EXPECT().Login(ctx, email, patSecret, "").Return(nil, errors.New("db down"))

				return etcdv3.NewAuthServer(d.tokens, true, etcdv3.WithPATLogin(d.pats)), ctx
			},
			wantCode: codes.Internal,
		},
		{
			name: "pat secret with auth disabled is not enabled",
			req:  &etcdserverpb.AuthenticateRequest{Name: email, Password: patSecret},
			mockFunc: func(ctx context.Context, d deps) (*etcdv3.AuthServer, context.Context) {
				return etcdv3.NewAuthServer(d.tokens, false, etcdv3.WithPATLogin(d.pats)), ctx
			},
			errIs: rpctypes.ErrGRPCAuthNotEnabled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut, ctx := tt.mockFunc(t.Context(), deps{
				tokens: etcdv3_mock.NewMocktokenAuthenticator(ctrl),
				pats:   etcdv3_mock.NewMockpatLogin(ctrl),
			})

			got, err := sut.Authenticate(ctx, tt.req)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Nil(t, got)

				return
			}
			if tt.wantCode != codes.OK {
				require.Error(t, err)
				assert.Equal(t, tt.wantCode, status.Code(err))
				assert.NotContains(t, err.Error(), "db down", "internal detail must not leak")

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.GetToken())
			assert.NotNil(t, got.GetHeader())
		})
	}
}
