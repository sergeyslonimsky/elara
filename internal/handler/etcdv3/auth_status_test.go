package etcdv3_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	etcdv3_mock "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
)

func TestAuthServer_AuthStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		enabled bool
	}{
		{name: "auth on", enabled: true},
		{name: "auth off", enabled: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			repo := etcdv3_mock.NewMockMaintenanceRepo(ctrl)
			repo.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(42), nil)

			s := etcdv3.NewAuthServer(etcdv3_mock.NewMocktokenAuthenticator(ctrl), repo, testAuthz(), tt.enabled)

			// No principal in ctx: AuthStatus answers callers that have not
			// logged in, as etcd does.
			resp, err := s.AuthStatus(t.Context(), &etcdserverpb.AuthStatusRequest{})
			require.NoError(t, err)
			assert.Equal(t, tt.enabled, resp.GetEnabled())
			assert.Equal(t, uint64(1), resp.GetAuthRevision(), "a stable auth revision")
			assert.Equal(t, int64(42), resp.GetHeader().GetRevision())
		})
	}
}
