package tokenscope_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

// TestAuthorizer_AuthorizeRange_NamespaceNames pins that a service token's
// namespace scope is matched byte for byte (ADR 0005): a star in a scoped name
// is no glob, and names differing only in case are different namespaces.
func TestAuthorizer_AuthorizeRange_NamespaceNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		grant   *domain.TokenGrant
		keys    domain.KeyRange
		errIs   error
		wantErr string
	}{
		{
			name:  "star name reaches its own key",
			grant: scoped(domain.RoleReader, "a*"),
			keys:  domaintest.SingleKeyRange(domain.KeyRef{Namespace: "a*", Path: "/k"}),
		},
		{
			name:  "star name reaches its whole namespace",
			grant: scoped(domain.RoleReader, "a*"),
			keys:  domaintest.NamespaceKeyRange("a*"),
		},
		{
			name:    "star name does not reach a namespace it would glob",
			grant:   scoped(domain.RoleReader, "a*"),
			keys:    domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ab", Path: "/k"}),
			errIs:   domain.ErrForbidden,
			wantErr: "namespace not in token scope",
		},
		{
			name:    "star name does not reach the whole of a globbed namespace",
			grant:   scoped(domain.RoleReader, "a*"),
			keys:    domaintest.NamespaceKeyRange("ab"),
			errIs:   domain.ErrForbidden,
			wantErr: "namespace not in token scope",
		},
		{
			name:    "star name does not reach its own prefix",
			grant:   scoped(domain.RoleReader, "a*"),
			keys:    domaintest.SingleKeyRange(domain.KeyRef{Namespace: "a", Path: "/k"}),
			errIs:   domain.ErrForbidden,
			wantErr: "namespace not in token scope",
		},
		{
			name:    "star name is not the unrestricted grant",
			grant:   scoped(domain.RoleReader, "a*"),
			keys:    domaintest.FullKeyRange(),
			errIs:   domain.ErrForbidden,
			wantErr: "range spanning multiple namespaces requires an unrestricted token",
		},
		{
			name:  "mixed case name reaches itself",
			grant: scoped(domain.RoleReader, "MyApp"),
			keys:  domaintest.SingleKeyRange(domain.KeyRef{Namespace: "MyApp", Path: "/k"}),
		},
		{
			name:    "mixed case name does not reach the lower case one",
			grant:   scoped(domain.RoleReader, "MyApp"),
			keys:    domaintest.SingleKeyRange(domain.KeyRef{Namespace: "myapp", Path: "/k"}),
			errIs:   domain.ErrForbidden,
			wantErr: "namespace not in token scope",
		},
		{
			name:    "lower case name does not reach the mixed case one",
			grant:   scoped(domain.RoleReader, "myapp"),
			keys:    domaintest.NamespaceKeyRange("MyApp"),
			errIs:   domain.ErrForbidden,
			wantErr: "namespace not in token scope",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tokenscope.New().AuthorizeRange(t.Context(), tt.grant, tt.keys, domain.ActionRead)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
