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

// bypass mirrors the principal the etcd interceptor injects under
// dangerously.skip.permissions: wildcard scope with RoleAdmin.
func bypass() *authctx.Principal {
	return &authctx.Principal{
		Kind:  authctx.PrincipalBypass,
		Scope: authctx.Scope{Namespaces: []string{"*"}, Role: domain.RoleAdmin},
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
		{
			name:      "bypass principal writes full keyspace",
			principal: bypass(),
			keys:      fullKeySpan,
			action:    domain.ActionWrite,
		},
		{
			name:      "bypass principal writes single key",
			principal: bypass(),
			keys:      singleKey,
			action:    domain.ActionWrite,
		},
		{
			name:      "token with admin role cannot write",
			principal: scoped(domain.RoleAdmin, "*"),
			keys:      singleKey,
			action:    domain.ActionWrite,
			errIs:     domain.ErrForbidden,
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

func TestAuthorizer_AuthorizeNamespaceAndWriter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		principal    *authctx.Principal
		namespace    string
		action       domain.Action
		namespaceErr error
		writerErr    error
	}{
		{
			name:      "nil principal",
			namespace: "ns",
			action:    domain.ActionWrite,
		},
		{
			name:      "bypass principal",
			principal: bypass(),
			namespace: "ns",
			action:    domain.ActionWrite,
		},
		{
			name:      "writer in scope",
			principal: scoped(domain.RoleWriter, "ns"),
			namespace: "ns",
			action:    domain.ActionWrite,
		},
		{
			name:         "writer out of scope",
			principal:    scoped(domain.RoleWriter, "other"),
			namespace:    "ns",
			action:       domain.ActionRead,
			namespaceErr: domain.ErrForbidden,
		},
		{
			name:         "reader writing",
			principal:    scoped(domain.RoleReader, "*"),
			namespace:    "ns",
			action:       domain.ActionWrite,
			namespaceErr: domain.ErrForbidden,
			writerErr:    domain.ErrForbidden,
		},
		{
			name:         "token with admin role",
			principal:    scoped(domain.RoleAdmin, "*"),
			namespace:    "ns",
			action:       domain.ActionWrite,
			namespaceErr: domain.ErrForbidden,
			writerErr:    domain.ErrForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			authz := tokenscope.New()

			err := authz.AuthorizeNamespace(t.Context(), tt.principal, tt.namespace, tt.action)
			if tt.namespaceErr != nil {
				require.ErrorIs(t, err, tt.namespaceErr)
			} else {
				require.NoError(t, err)
			}

			err = authz.AuthorizeWriter(t.Context(), tt.principal)
			if tt.writerErr != nil {
				require.ErrorIs(t, err, tt.writerErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
