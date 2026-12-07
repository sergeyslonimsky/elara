package etcdv3

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	auth2 "github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

// prodAuthz is the authorizer production wires in.
func prodAuthz() Authorizer {
	return etcdauthz.New(tokenscope.New(), nil)
}

// authDisabledCtx is a request context as the interceptor leaves it with
// client authentication off.
func authDisabledCtx(t *testing.T) context.Context {
	t.Helper()

	return auth2.WithPrincipal(t.Context(), &domain.Principal{Kind: domain.PrincipalAuthDisabled})
}

func tokenPrincipal(role domain.Role, namespaces ...string) *domain.Principal {
	return &domain.Principal{
		Kind:  domain.PrincipalServiceToken,
		Token: &domain.TokenGrant{Namespaces: namespaces, Role: role},
	}
}

func TestKVServer_CheckAccess_ServiceToken(t *testing.T) {
	t.Parallel()

	s := &KVServer{authz: etcdauthz.New(tokenscope.New(), nil)}

	tests := []struct {
		name      string
		principal *domain.Principal
		namespace string
		action    domain.Action
		wantCode  codes.Code
	}{
		{
			name:      "allow all when auth is disabled",
			principal: &domain.Principal{Kind: domain.PrincipalAuthDisabled},
			namespace: "prod",
			action:    domain.ActionWrite,
			wantCode:  codes.OK,
		},
		{
			name:      "allow matching namespace",
			principal: tokenPrincipal(domain.RoleReader, "prod"),
			namespace: "prod",
			action:    domain.ActionRead,
			wantCode:  codes.OK,
		},
		{
			name:      "allow star wildcard",
			principal: tokenPrincipal(domain.RoleWriter, "*"),
			namespace: "secret",
			action:    domain.ActionWrite,
			wantCode:  codes.OK,
		},
		{
			name:      "deny non-matching namespace",
			principal: tokenPrincipal(domain.RoleReader, "prod"),
			namespace: "staging",
			action:    domain.ActionRead,
			wantCode:  codes.PermissionDenied,
		},
		{
			name:      "deny write for reader role",
			principal: tokenPrincipal(domain.RoleReader, "prod"),
			namespace: "prod",
			action:    domain.ActionWrite,
			wantCode:  codes.PermissionDenied,
		},
		{
			name:      "deny a principal of no known kind",
			principal: &domain.Principal{},
			namespace: "prod",
			action:    domain.ActionRead,
			wantCode:  codes.PermissionDenied,
		},
		{
			name:      "deny a request without a principal",
			namespace: "prod",
			action:    domain.ActionRead,
			wantCode:  status.Code(rpctypes.ErrGRPCUserEmpty),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			if tt.principal != nil {
				ctx = auth2.WithPrincipal(ctx, tt.principal)
			}

			err := s.checkAccess(ctx, domain.KeyRef{Namespace: tt.namespace, Path: "/k"}, tt.action)
			if tt.wantCode == codes.OK {
				assert.NoError(t, err)
			} else {
				assert.Equal(t, tt.wantCode, status.Code(err))
			}
		})
	}
}
