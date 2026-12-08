package service_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/di/service"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// With PATs off the handlers' authorizer has no PAT rules, so a PAT principal
// that somehow got past admission is still refused. MemberList is an
// operation the PAT rules allow to any PAT, so only the wiring can refuse it.
func TestNewEtcdHandlers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		auth      service.EtcdAuth
		principal *domain.Principal
		wantCode  codes.Code
	}{
		{
			name:      "pats off refuses a pat principal",
			auth:      service.EtcdAuth{Enabled: true, PATs: false},
			principal: domain.PATPrincipal(domain.PATGrant{PATID: "p1", OwnerID: "owner-1"}),
			wantCode:  codes.PermissionDenied,
		},
		{
			name:      "pats on judges a pat principal by the pat rules",
			auth:      service.EtcdAuth{Enabled: true, PATs: true},
			principal: domain.PATPrincipal(domain.PATGrant{PATID: "p1", OwnerID: "owner-1"}),
			wantCode:  codes.OK,
		},
		{
			name: "pats off still admits a service token",
			auth: service.EtcdAuth{Enabled: true, PATs: false},
			principal: domain.ServiceTokenPrincipal(
				domain.TokenGrant{Namespaces: []string{"*"}, Role: domain.RoleReader},
			),
			wantCode: codes.OK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store, err := bbolt.Open(filepath.Join(t.TempDir(), "elara.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = store.Close() })

			adapters := &service.Adapters{ConfigRepo: configrepo.NewRepository(pkgbbolt.NewManager(store.DB()))}
			clientURLs := []string{"http://elara.test:2379"}
			handlers := service.NewEtcdHandlers(adapters, &service.Services{}, service.EtcdSettings{
				Auth:       tt.auth,
				ClientURLs: clientURLs,
			})

			ctx := authctx.WithPrincipal(t.Context(), tt.principal)

			resp, err := handlers.Cluster.MemberList(ctx, &etcdserverpb.MemberListRequest{})

			assert.Equal(t, tt.wantCode, status.Code(err), "err: %v", err)

			if err == nil {
				require.Len(t, resp.GetMembers(), 1)
				assert.Equal(t, clientURLs, resp.GetMembers()[0].GetClientURLs(), "the configured URLs are advertised")
			}
		})
	}
}
