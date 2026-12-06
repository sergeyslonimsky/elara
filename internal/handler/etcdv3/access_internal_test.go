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

	tests := []struct {
		name    string
		claims  *authctx.Claims
		startNS string
		endNS   string
		action  domain.Action
		errIs   error
	}{
		{
			name:    "single key in scope",
			claims:  &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleReader)},
			startNS: "ns",
			action:  domain.ActionRead,
		},
		{
			name:    "single key out of scope",
			claims:  &authctx.Claims{Namespaces: []string{"other"}, Role: string(domain.RoleReader)},
			startNS: "ns",
			action:  domain.ActionRead,
			errIs:   rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:    "bounded range within one namespace",
			claims:  &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleReader)},
			startNS: "ns",
			endNS:   "ns",
			action:  domain.ActionRead,
		},
		{
			name:    "scan all with scoped token denied",
			claims:  &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleWriter)},
			startNS: "ns",
			endNS:   "\x00",
			action:  domain.ActionRead,
			errIs:   rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:    "scan all with wildcard reader read",
			claims:  &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			startNS: "ns",
			endNS:   "\x00",
			action:  domain.ActionRead,
		},
		{
			name:    "scan all with wildcard reader write denied",
			claims:  &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			startNS: "ns",
			endNS:   "\x00",
			action:  domain.ActionWrite,
			errIs:   rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:    "scan all with wildcard writer write",
			claims:  &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleWriter)},
			startNS: "ns",
			endNS:   "\x00",
			action:  domain.ActionWrite,
		},
		{
			name:    "cross namespace range with both bounds in scope denied",
			claims:  &authctx.Claims{Namespaces: []string{"a", "c"}, Role: string(domain.RoleReader)},
			startNS: "a",
			endNS:   "c",
			action:  domain.ActionRead,
			errIs:   rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:    "cross namespace range with wildcard",
			claims:  &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			startNS: "a",
			endNS:   "c",
			action:  domain.ActionRead,
		},
		{
			name:    "scoped write with reader role denied",
			claims:  &authctx.Claims{Namespaces: []string{"ns"}, Role: string(domain.RoleReader)},
			startNS: "ns",
			endNS:   "ns",
			action:  domain.ActionWrite,
			errIs:   rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:    "nil claims single key",
			startNS: "ns",
			action:  domain.ActionWrite,
		},
		{
			name:    "nil claims bounded range",
			startNS: "ns",
			endNS:   "ns",
			action:  domain.ActionWrite,
		},
		{
			name:    "nil claims scan all",
			startNS: "ns",
			endNS:   "\x00",
			action:  domain.ActionWrite,
		},
		{
			name:    "nil claims cross namespace range",
			startNS: "a",
			endNS:   "c",
			action:  domain.ActionWrite,
		},
		{
			name:    "full keyspace with wildcard reader read",
			claims:  &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			startNS: "",
			endNS:   "\x00",
			action:  domain.ActionRead,
		},
		{
			name:    "full keyspace with wildcard reader write denied",
			claims:  &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleReader)},
			startNS: "",
			endNS:   "\x00",
			action:  domain.ActionWrite,
			errIs:   rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:    "full keyspace with wildcard writer write",
			claims:  &authctx.Claims{Namespaces: []string{"*"}, Role: string(domain.RoleWriter)},
			startNS: "",
			endNS:   "\x00",
			action:  domain.ActionWrite,
		},
		{
			name:    "full keyspace with scoped token denied",
			claims:  &authctx.Claims{Namespaces: []string{"prod"}, Role: string(domain.RoleWriter)},
			startNS: "",
			endNS:   "\x00",
			action:  domain.ActionRead,
			errIs:   rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:    "nil claims full keyspace",
			startNS: "",
			endNS:   "\x00",
			action:  domain.ActionWrite,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := checkRangeAccess(t.Context(), tt.claims, tt.startNS, tt.endNS, tt.action)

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
