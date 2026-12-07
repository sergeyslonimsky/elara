//go:build integration

package integration_test

import (
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/sergeyslonimsky/elara/internal/domain"
	profilev1 "github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1/profilev1connect"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// TestIntegration_PAT_RejectedOnConnectRPC checks that a PAT works on the etcd
// port only: the same PAT that logs in there is refused as unauthenticated by
// the ConnectRPC API, while the owner's session in the same header is
// accepted.
func TestIntegration_PAT_RejectedOnConnectRPC(t *testing.T) {
	t.Parallel()

	const (
		email = "pat-connect@example.com"
		group = "pat-connect"
	)

	tests := []struct {
		name     string
		header   func(session, pat string) (string, string)
		wantCode connect.Code
	}{
		{
			name: "owner's session as Bearer",
			header: func(session, _ string) (string, string) {
				return "Authorization", "Bearer " + session
			},
		},
		{
			name: "pat as Bearer",
			header: func(_, pat string) (string, string) {
				return "Authorization", "Bearer " + pat
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "pat as session cookie",
			header: func(_, pat string) (string, string) {
				return "Cookie", itest.SessionCookieName + "=" + pat
			},
			wantCode: connect.CodeUnauthenticated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			session := s.AddPersona(t, email, group,
				itest.NamespacePerms(group, []domain.Action{domain.ActionRead}, "prod"))
			pat := s.IssuePAT(t, email, domain.PATScope{}).Secret

			// The PAT is live: it logs in and reads on the etcd port.
			etcd, err := clientv3.New(clientv3.Config{
				Endpoints:   []string{s.StartEtcdWithAuth(t)},
				Username:    email,
				Password:    pat,
				DialTimeout: 5 * time.Second,
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = etcd.Close() })

			_, err = etcd.Get(t.Context(), "/prod/api.json")
			require.NoError(t, err)

			client := profilev1connect.NewProfileServiceClient(http.DefaultClient, s.Server.URL)
			req := connect.NewRequest(&profilev1.MeRequest{})
			req.Header().Set(tt.header(session, pat))

			_, err = client.Me(t.Context(), req)
			if tt.wantCode != 0 {
				require.Equal(t, tt.wantCode, connect.CodeOf(err), "err: %v", err)

				return
			}

			require.NoError(t, err)
		})
	}
}
