package etcdv3

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestCheckRangeAccess(t *testing.T) {
	t.Parallel()

	var (
		singleKey = domain.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})
		withinNS  = domain.KeyRangeBetween(
			domain.KeyRef{Namespace: "ns", Path: "/a"},
			domain.KeyRef{Namespace: "ns", Path: "/z"},
		)
		scanAll = domain.KeyRangeFrom(domain.KeyRef{Namespace: "ns", Path: "/"})
		crossNS = domain.KeyRangeBetween(
			domain.KeyRef{Namespace: "a", Path: "/"},
			domain.KeyRef{Namespace: "c", Path: "/"},
		)
		fullKeySpan = domain.FullKeyRange()
	)

	tests := []struct {
		name   string
		claims *authctx.Claims
		keys   domain.KeyRange
		action domain.Action
		errIs  error
	}{
		{
			name:   "single key in scope",
			claims: &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleReader)},
			keys:   singleKey,
			action: domain.ActionRead,
		},
		{
			name:   "single key out of scope",
			claims: &authctx.Claims{Namespaces: []string{"other"}, Role: string(domain.RoleReader)},
			keys:   singleKey,
			action: domain.ActionRead,
			errIs:  rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "bounded range within one namespace",
			claims: &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleReader)},
			keys:   withinNS,
			action: domain.ActionRead,
		},
		{
			name:   "scan all with scoped token denied",
			claims: &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleWriter)},
			keys:   scanAll,
			action: domain.ActionRead,
			errIs:  rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "scan all with wildcard reader read",
			claims: &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			keys:   scanAll,
			action: domain.ActionRead,
		},
		{
			name:   "scan all with wildcard reader write denied",
			claims: &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			keys:   scanAll,
			action: domain.ActionWrite,
			errIs:  rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "scan all with wildcard writer write",
			claims: &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleWriter)},
			keys:   scanAll,
			action: domain.ActionWrite,
		},
		{
			name:   "cross namespace range with both bounds in scope denied",
			claims: &authctx.Claims{Namespaces: []string{"a", "c"}, Role: string(domain.RoleReader)},
			keys:   crossNS,
			action: domain.ActionRead,
			errIs:  rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "cross namespace range with wildcard",
			claims: &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			keys:   crossNS,
			action: domain.ActionRead,
		},
		{
			name:   "scoped write with reader role denied",
			claims: &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleReader)},
			keys:   withinNS,
			action: domain.ActionWrite,
			errIs:  rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "nil claims single key",
			keys:   singleKey,
			action: domain.ActionWrite,
		},
		{
			name:   "nil claims bounded range",
			keys:   withinNS,
			action: domain.ActionWrite,
		},
		{
			name:   "nil claims scan all",
			keys:   scanAll,
			action: domain.ActionWrite,
		},
		{
			name:   "nil claims cross namespace range",
			keys:   crossNS,
			action: domain.ActionWrite,
		},
		{
			name:   "full keyspace with wildcard reader read",
			claims: &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			keys:   fullKeySpan,
			action: domain.ActionRead,
		},
		{
			name:   "full keyspace with wildcard reader write denied",
			claims: &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			keys:   fullKeySpan,
			action: domain.ActionWrite,
			errIs:  rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "full keyspace with wildcard writer write",
			claims: &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleWriter)},
			keys:   fullKeySpan,
			action: domain.ActionWrite,
		},
		{
			name:   "full keyspace with scoped token denied",
			claims: &authctx.Claims{Namespaces: []string{"prod"}, Role: string(domain.RoleWriter)},
			keys:   fullKeySpan,
			action: domain.ActionRead,
			errIs:  rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:   "nil claims full keyspace",
			keys:   fullKeySpan,
			action: domain.ActionWrite,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := checkRangeAccess(t.Context(), tt.claims, tt.keys, tt.action)

			if tt.errIs != nil {
				// The canonical value is what clientv3 maps to rpctypes.ErrPermissionDenied;
				// the reason (namespace, range shape) is logged, not sent.
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
		})
	}
}
