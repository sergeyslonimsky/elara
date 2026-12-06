package tokenscope_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

func scoped(role domain.Role, namespaces ...string) *authctx.Principal {
	return &authctx.Principal{
		Kind:  authctx.PrincipalServiceToken,
		Scope: authctx.Scope{Namespaces: namespaces, Role: role},
	}
}

func TestAuthorizer_AuthorizeRange(t *testing.T) {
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
		name      string
		principal *authctx.Principal
		keys      domain.KeyRange
		action    domain.Action
		errIs     error
	}{
		{
			name:      "single key in scope",
			principal: scoped(domain.RoleReader, "ns"),
			keys:      singleKey,
			action:    domain.ActionRead,
		},
		{
			name:      "single key out of scope",
			principal: scoped(domain.RoleReader, "other"),
			keys:      singleKey,
			action:    domain.ActionRead,
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "bounded range within one namespace",
			principal: scoped(domain.RoleReader, "ns"),
			keys:      withinNS,
			action:    domain.ActionRead,
		},
		{
			name:      "scan all with scoped token denied",
			principal: scoped(domain.RoleWriter, "ns"),
			keys:      scanAll,
			action:    domain.ActionRead,
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "scan all with wildcard reader read",
			principal: scoped(domain.RoleReader, "*"),
			keys:      scanAll,
			action:    domain.ActionRead,
		},
		{
			name:      "scan all with wildcard reader write denied",
			principal: scoped(domain.RoleReader, "*"),
			keys:      scanAll,
			action:    domain.ActionWrite,
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "scan all with wildcard writer write",
			principal: scoped(domain.RoleWriter, "*"),
			keys:      scanAll,
			action:    domain.ActionWrite,
		},
		{
			name:      "cross namespace range with both bounds in scope denied",
			principal: scoped(domain.RoleReader, "a", "c"),
			keys:      crossNS,
			action:    domain.ActionRead,
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "cross namespace range with wildcard",
			principal: scoped(domain.RoleReader, "*"),
			keys:      crossNS,
			action:    domain.ActionRead,
		},
		{
			name:      "scoped write with reader role denied",
			principal: scoped(domain.RoleReader, "ns"),
			keys:      withinNS,
			action:    domain.ActionWrite,
			errIs:     domain.ErrForbidden,
		},
		{
			name:   "nil principal single key",
			keys:   singleKey,
			action: domain.ActionWrite,
		},
		{
			name:   "nil principal bounded range",
			keys:   withinNS,
			action: domain.ActionWrite,
		},
		{
			name:   "nil principal scan all",
			keys:   scanAll,
			action: domain.ActionWrite,
		},
		{
			name:   "nil principal cross namespace range",
			keys:   crossNS,
			action: domain.ActionWrite,
		},
		{
			name:      "full keyspace with wildcard reader read",
			principal: scoped(domain.RoleReader, "*"),
			keys:      fullKeySpan,
			action:    domain.ActionRead,
		},
		{
			name:      "full keyspace with wildcard reader write denied",
			principal: scoped(domain.RoleReader, "*"),
			keys:      fullKeySpan,
			action:    domain.ActionWrite,
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "full keyspace with wildcard writer write",
			principal: scoped(domain.RoleWriter, "*"),
			keys:      fullKeySpan,
			action:    domain.ActionWrite,
		},
		{
			name:      "full keyspace with scoped token denied",
			principal: scoped(domain.RoleWriter, "prod"),
			keys:      fullKeySpan,
			action:    domain.ActionRead,
			errIs:     domain.ErrForbidden,
		},
		{
			name:   "nil principal full keyspace",
			keys:   fullKeySpan,
			action: domain.ActionWrite,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tokenscope.New().AuthorizeRange(t.Context(), tt.principal, tt.keys, tt.action)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
		})
	}
}
