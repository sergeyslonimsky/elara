package tokenscope_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

func scoped(role domain.Role, namespaces ...string) *domain.Principal {
	return &domain.Principal{
		Kind:  domain.PrincipalServiceToken,
		Token: &domain.TokenGrant{Namespaces: namespaces, Role: role},
	}
}

func TestAuthorizer_AuthorizeRange(t *testing.T) {
	t.Parallel()

	var (
		singleKey = domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})
		withinNS  = domaintest.KeyRangeBetween(
			domain.KeyRef{Namespace: "ns", Path: "/a"},
			domain.KeyRef{Namespace: "ns", Path: "/z"})

		scanAll = domaintest.KeyRangeFrom(domain.KeyRef{Namespace: "ns", Path: "/"})
		crossNS = domaintest.KeyRangeBetween(
			domain.KeyRef{Namespace: "a", Path: "/"},
			domain.KeyRef{Namespace: "c", Path: "/"})

		fullKeySpan = domaintest.FullKeyRange()
	)

	tests := []struct {
		name      string
		principal *domain.Principal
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
			name:   "nil principal single key refused",
			keys:   singleKey,
			action: domain.ActionRead,
			errIs:  domain.ErrForbidden,
		},
		{
			name:   "nil principal cross namespace range refused",
			keys:   crossNS,
			action: domain.ActionRead,
			errIs:  domain.ErrForbidden,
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
			name:      "bypass principal refused: not a token",
			principal: &domain.Principal{Kind: domain.PrincipalBypass},
			keys:      singleKey,
			action:    domain.ActionRead,
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "auth-disabled principal refused: not a token",
			principal: &domain.Principal{Kind: domain.PrincipalAuthDisabled},
			keys:      fullKeySpan,
			action:    domain.ActionRead,
			errIs:     domain.ErrForbidden,
		},
		{
			name:      "service-token kind without a grant refused",
			principal: &domain.Principal{Kind: domain.PrincipalServiceToken},
			keys:      singleKey,
			action:    domain.ActionRead,
			errIs:     domain.ErrForbidden,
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
		principal    *domain.Principal
		namespace    string
		action       domain.Action
		namespaceErr error
		writerErr    error
	}{
		{
			name:         "nil principal refused",
			namespace:    "ns",
			action:       domain.ActionRead,
			namespaceErr: domain.ErrForbidden,
			writerErr:    domain.ErrForbidden,
		},
		{
			name:         "bypass principal refused: not a token",
			principal:    &domain.Principal{Kind: domain.PrincipalBypass},
			namespace:    "ns",
			action:       domain.ActionRead,
			namespaceErr: domain.ErrForbidden,
			writerErr:    domain.ErrForbidden,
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

			key := domaintest.SingleKeyRange(domain.KeyRef{Namespace: tt.namespace, Path: "/k"})

			err := authz.AuthorizeRange(t.Context(), tt.principal, key, tt.action)
			if tt.namespaceErr != nil {
				require.ErrorIs(t, err, tt.namespaceErr)
			} else {
				require.NoError(t, err)
			}

			err = authz.AuthorizeOperation(t.Context(), tt.principal, domain.EtcdOpLeaseGrant)
			if tt.writerErr != nil {
				require.ErrorIs(t, err, tt.writerErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestAuthorizer_AuthorizeOperation(t *testing.T) {
	t.Parallel()

	writer := scoped(domain.RoleWriter, "ns")
	reader := scoped(domain.RoleReader, "*")

	type opCase struct {
		name      string
		principal *domain.Principal
		op        domain.EtcdOperation
		errIs     error
		wantErr   string
	}

	// 15 fixed cases, 5 superadmin-only operations × 4 principals.
	tests := make([]opCase, 0, 15+5*4)
	tests = append(tests, []opCase{
		{name: "writer grants a lease", principal: writer, op: domain.EtcdOpLeaseGrant},
		{name: "writer keeps a lease alive", principal: writer, op: domain.EtcdOpLeaseKeepAlive},
		{name: "writer revokes a lease", principal: writer, op: domain.EtcdOpLeaseRevoke},
		{
			name: "reader may not grant", principal: reader, op: domain.EtcdOpLeaseGrant,
			errIs: domain.ErrForbidden,
		},
		{
			name: "reader may not keep alive", principal: reader, op: domain.EtcdOpLeaseKeepAlive,
			errIs: domain.ErrForbidden,
		},
		{
			name: "reader may not revoke", principal: reader, op: domain.EtcdOpLeaseRevoke,
			errIs: domain.ErrForbidden,
		},
		{name: "reader reads a lease TTL", principal: reader, op: domain.EtcdOpLeaseTimeToLive},
		{name: "reader lists leases", principal: reader, op: domain.EtcdOpLeaseList},
		{name: "reader compacts", principal: reader, op: domain.EtcdOpCompact},
		{name: "reader reads status", principal: reader, op: domain.EtcdOpMaintenanceStatus},
		{name: "reader reads alarms", principal: reader, op: domain.EtcdOpMaintenanceAlarm},
		{name: "reader lists members", principal: reader, op: domain.EtcdOpMemberList},
		{
			name: "wildcard writer may not snapshot", principal: scoped(domain.RoleWriter, "*"),
			op: domain.EtcdOpSnapshot, errIs: domain.ErrForbidden,
		},
		{
			name: "unknown operation refused", principal: writer, op: domain.EtcdOperation("defrag"),
			errIs: domain.ErrForbidden,
		},
		{
			name: "non-token principal refused", principal: &domain.Principal{Kind: domain.PrincipalAuthDisabled},
			op: domain.EtcdOpMemberList, errIs: domain.ErrForbidden,
		},
	}...)

	// The RPCs exposing the whole store or its access model are refused to
	// every service token, even a writer on every namespace.
	for _, op := range []domain.EtcdOperation{
		domain.EtcdOpHashKV,
		domain.EtcdOpAuthUserList,
		domain.EtcdOpAuthUserGet,
		domain.EtcdOpAuthRoleList,
		domain.EtcdOpAuthRoleGet,
	} {
		for _, principal := range []struct {
			name      string
			principal *domain.Principal
		}{
			{name: "namespace writer", principal: writer},
			{name: "wildcard reader", principal: reader},
			{name: "wildcard writer", principal: scoped(domain.RoleWriter, "*")},
			{name: "wildcard admin", principal: scoped(domain.RoleAdmin, "*")},
		} {
			tests = append(tests, opCase{
				name:      principal.name + " may not " + string(op),
				principal: principal.principal,
				op:        op,
				errIs:     domain.ErrForbidden,
				wantErr:   "is not available to a service token",
			})
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tokenscope.New().AuthorizeOperation(t.Context(), tt.principal, tt.op)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
