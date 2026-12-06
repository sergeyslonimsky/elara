package etcdv3

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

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
		wantErr string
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
			wantErr: `permission denied for namespace "ns"`,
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
			wantErr: "range spanning multiple namespaces requires an unrestricted token",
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
			wantErr: "range spanning multiple namespaces requires an unrestricted token",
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
			wantErr: "range spanning multiple namespaces requires an unrestricted token",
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
			wantErr: `permission denied for namespace "ns"`,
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := checkRangeAccess(tt.claims, tt.startNS, tt.endNS, tt.action)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Equal(t, codes.PermissionDenied, status.Code(err))

				return
			}

			require.NoError(t, err)
		})
	}
}
