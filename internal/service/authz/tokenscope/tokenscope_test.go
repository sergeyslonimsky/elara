package tokenscope_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

func scoped(role domain.Role, namespaces ...string) *domain.TokenGrant {
	return &domain.TokenGrant{Namespaces: namespaces, Role: role}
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
		name    string
		grant   *domain.TokenGrant
		keys    domain.KeyRange
		action  domain.Action
		errIs   error
		wantErr string
	}{
		{
			name:   "single key in scope",
			grant:  scoped(domain.RoleReader, "ns"),
			keys:   singleKey,
			action: domain.ActionRead,
		},
		{
			name:   "single key out of scope",
			grant:  scoped(domain.RoleReader, "other"),
			keys:   singleKey,
			action: domain.ActionRead,
			errIs:  domain.ErrForbidden,
		},
		{
			name:   "bounded range within one namespace",
			grant:  scoped(domain.RoleReader, "ns"),
			keys:   withinNS,
			action: domain.ActionRead,
		},
		{
			name:   "scan all with scoped token denied",
			grant:  scoped(domain.RoleWriter, "ns"),
			keys:   scanAll,
			action: domain.ActionRead,
			errIs:  domain.ErrForbidden,
		},
		{
			name:   "scan all with wildcard reader read",
			grant:  scoped(domain.RoleReader, "*"),
			keys:   scanAll,
			action: domain.ActionRead,
		},
		{
			name:   "scan all with wildcard reader write denied",
			grant:  scoped(domain.RoleReader, "*"),
			keys:   scanAll,
			action: domain.ActionWrite,
			errIs:  domain.ErrForbidden,
		},
		{
			name:   "scan all with wildcard writer write",
			grant:  scoped(domain.RoleWriter, "*"),
			keys:   scanAll,
			action: domain.ActionWrite,
		},
		{
			name:   "cross namespace range with both bounds in scope denied",
			grant:  scoped(domain.RoleReader, "a", "c"),
			keys:   crossNS,
			action: domain.ActionRead,
			errIs:  domain.ErrForbidden,
		},
		{
			name:   "cross namespace range with wildcard",
			grant:  scoped(domain.RoleReader, "*"),
			keys:   crossNS,
			action: domain.ActionRead,
		},
		{
			name:   "scoped write with reader role denied",
			grant:  scoped(domain.RoleReader, "ns"),
			keys:   withinNS,
			action: domain.ActionWrite,
			errIs:  domain.ErrForbidden,
		},
		{
			name:    "nil grant single key refused",
			keys:    singleKey,
			action:  domain.ActionRead,
			errIs:   domain.ErrForbidden,
			wantErr: "no service token grant",
		},
		{
			name:    "nil grant cross namespace range refused",
			keys:    crossNS,
			action:  domain.ActionRead,
			errIs:   domain.ErrForbidden,
			wantErr: "no service token grant",
		},
		{
			name:    "nil grant refused before the key range is checked",
			keys:    domain.KeyRange{},
			action:  domain.ActionRead,
			errIs:   domain.ErrForbidden,
			wantErr: "no service token grant",
		},
		{
			name:   "full keyspace with wildcard reader read",
			grant:  scoped(domain.RoleReader, "*"),
			keys:   fullKeySpan,
			action: domain.ActionRead,
		},
		{
			name:   "full keyspace with wildcard reader write denied",
			grant:  scoped(domain.RoleReader, "*"),
			keys:   fullKeySpan,
			action: domain.ActionWrite,
			errIs:  domain.ErrForbidden,
		},
		{
			name:   "full keyspace with wildcard writer write",
			grant:  scoped(domain.RoleWriter, "*"),
			keys:   fullKeySpan,
			action: domain.ActionWrite,
		},
		{
			name:   "full keyspace with scoped token denied",
			grant:  scoped(domain.RoleWriter, "prod"),
			keys:   fullKeySpan,
			action: domain.ActionRead,
			errIs:  domain.ErrForbidden,
		},
		{
			name:   "token with admin role cannot write",
			grant:  scoped(domain.RoleAdmin, "*"),
			keys:   singleKey,
			action: domain.ActionWrite,
			errIs:  domain.ErrForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tokenscope.New().AuthorizeRange(t.Context(), tt.grant, tt.keys, tt.action)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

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
		grant        *domain.TokenGrant
		namespace    string
		action       domain.Action
		namespaceErr error
		writerErr    error
	}{
		{
			name:         "nil grant refused",
			namespace:    "ns",
			action:       domain.ActionRead,
			namespaceErr: domain.ErrForbidden,
			writerErr:    domain.ErrForbidden,
		},
		{
			name:      "writer in scope",
			grant:     scoped(domain.RoleWriter, "ns"),
			namespace: "ns",
			action:    domain.ActionWrite,
		},
		{
			name:         "writer out of scope",
			grant:        scoped(domain.RoleWriter, "other"),
			namespace:    "ns",
			action:       domain.ActionRead,
			namespaceErr: domain.ErrForbidden,
		},
		{
			name:         "reader writing",
			grant:        scoped(domain.RoleReader, "*"),
			namespace:    "ns",
			action:       domain.ActionWrite,
			namespaceErr: domain.ErrForbidden,
			writerErr:    domain.ErrForbidden,
		},
		{
			name:         "token with admin role",
			grant:        scoped(domain.RoleAdmin, "*"),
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

			err := authz.AuthorizeRange(t.Context(), tt.grant, key, tt.action)
			if tt.namespaceErr != nil {
				require.ErrorIs(t, err, tt.namespaceErr)
			} else {
				require.NoError(t, err)
			}

			err = authz.AuthorizeOperation(t.Context(), tt.grant, domain.EtcdOpLeaseGrant)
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
		name    string
		grant   *domain.TokenGrant
		op      domain.EtcdOperation
		errIs   error
		wantErr string
	}

	// 16 fixed cases, 5 superadmin-only operations × 4 grants.
	tests := make([]opCase, 0, 16+5*4)
	tests = append(tests, []opCase{
		{name: "writer grants a lease", grant: writer, op: domain.EtcdOpLeaseGrant},
		{name: "writer keeps a lease alive", grant: writer, op: domain.EtcdOpLeaseKeepAlive},
		{name: "writer revokes a lease", grant: writer, op: domain.EtcdOpLeaseRevoke},
		{
			name: "reader may not grant", grant: reader, op: domain.EtcdOpLeaseGrant,
			errIs: domain.ErrForbidden,
		},
		{
			name: "reader may not keep alive", grant: reader, op: domain.EtcdOpLeaseKeepAlive,
			errIs: domain.ErrForbidden,
		},
		{
			name: "reader may not revoke", grant: reader, op: domain.EtcdOpLeaseRevoke,
			errIs: domain.ErrForbidden,
		},
		{name: "reader reads a lease TTL", grant: reader, op: domain.EtcdOpLeaseTimeToLive},
		{name: "reader lists leases", grant: reader, op: domain.EtcdOpLeaseList},
		{name: "reader compacts", grant: reader, op: domain.EtcdOpCompact},
		{name: "reader reads status", grant: reader, op: domain.EtcdOpMaintenanceStatus},
		{name: "reader reads alarms", grant: reader, op: domain.EtcdOpMaintenanceAlarm},
		{name: "reader lists members", grant: reader, op: domain.EtcdOpMemberList},
		{
			name: "wildcard writer may not snapshot", grant: scoped(domain.RoleWriter, "*"),
			op: domain.EtcdOpSnapshot, errIs: domain.ErrForbidden,
		},
		{
			name: "unknown operation refused", grant: writer, op: domain.EtcdOperation("defrag"),
			errIs: domain.ErrForbidden,
		},
		{
			name: "nil grant refused an open operation", op: domain.EtcdOpMemberList,
			errIs: domain.ErrForbidden, wantErr: "no service token grant",
		},
		{
			name: "nil grant refused a lease grant", op: domain.EtcdOpLeaseGrant,
			errIs: domain.ErrForbidden, wantErr: "no service token grant",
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
		for _, grant := range []struct {
			name  string
			grant *domain.TokenGrant
		}{
			{name: "namespace writer", grant: writer},
			{name: "wildcard reader", grant: reader},
			{name: "wildcard writer", grant: scoped(domain.RoleWriter, "*")},
			{name: "wildcard admin", grant: scoped(domain.RoleAdmin, "*")},
		} {
			tests = append(tests, opCase{
				name:    grant.name + " may not " + string(op),
				grant:   grant.grant,
				op:      op,
				errIs:   domain.ErrForbidden,
				wantErr: "is not available to a service token",
			})
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tokenscope.New().AuthorizeOperation(t.Context(), tt.grant, tt.op)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
