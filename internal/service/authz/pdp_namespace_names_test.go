package authz_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/casbin"
	"github.com/sergeyslonimsky/elara/internal/service/authz"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	policyrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/policy"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const namespaceNamesMember = "00000000-0000-0000-0000-0000000000b1"

// grantNamespaceToMember stores, through a real bbolt-backed Casbin enforcer,
// the canonical groups-only layout for one namespace grant:
//
//	g, <member>, group:devs, *
//	p, group:devs, namespace:<grantNS>, namespace, read
//
// It returns a PDP over the live enforcer, then one over an enforcer freshly
// loaded from the same bbolt file, so a name that does not survive the policy
// adapter's round trip shows up as a difference between the two.
func grantNamespaceToMember(t *testing.T, grantNS string) (*authz.PDP, *authz.PDP) {
	t.Helper()

	store, err := bbolt.Open(filepath.Join(t.TempDir(), "casbin.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	txm := bbolt.NewManager(store.DB())
	policies := policyrepo.NewRepository(pkgbbolt.NewManager(store.DB()))

	e, err := casbin.NewEnforcer(policies)
	require.NoError(t, err)

	require.NoError(t, e.WriteTx(t.Context(), txm, func(_ context.Context, txe *casbin.TxEnforcer) error {
		if err := txe.AddRoleForUser(
			namespaceNamesMember,
			domain.GroupResource("devs"),
			domain.MembershipDomain,
		); err != nil {
			return err
		}

		return txe.AddPolicy(
			domain.GroupResource("devs"),
			domain.NamespaceResource(grantNS),
			string(domain.ObjectNamespace),
			string(domain.ActionRead),
		)
	}))

	fresh, err := casbin.NewEnforcer(policies)
	require.NoError(t, err)

	return authz.NewPDP(e), authz.NewPDP(fresh)
}

// TestPDP_NamespaceNames pins what ADR 0005 relies on in the RBAC layer: a
// namespace name is compared byte for byte as a Casbin p-rule domain. Glob
// characters, case, and the separators of Casbin's CSV policy format carry no
// meaning, and survive a reload from bbolt.
func TestPDP_NamespaceNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		grantNS string
		allowed []string
		denied  []string
	}{
		{
			name:    "star in a name is literal, not a glob",
			grantNS: "a*",
			allowed: []string{"a*"},
			denied:  []string{"ab", "a", "abc", "a*b", domain.DomainAll},
		},
		{
			name:    "names differing only in case are distinct",
			grantNS: "MyApp",
			allowed: []string{"MyApp"},
			denied:  []string{"myapp", "MYAPP", "myApp"},
		},
		{
			name:    "lower case grant does not reach the mixed case name",
			grantNS: "myapp",
			allowed: []string{"myapp"},
			denied:  []string{"MyApp"},
		},
		{
			name:    "question mark is literal",
			grantNS: "my?app",
			allowed: []string{"my?app"},
			denied:  []string{"myXapp", "my", "myapp"},
		},
		{
			name:    "colon is literal",
			grantNS: "a:b",
			allowed: []string{"a:b"},
			denied:  []string{"a", "b", "a:"},
		},
		{
			name:    "comma is not a policy field separator",
			grantNS: "x,y",
			allowed: []string{"x,y"},
			denied:  []string{"x", "y"},
		},
		{
			name:    "every separator at once",
			grantNS: "a?b:c,d*",
			allowed: []string{"a?b:c,d*"},
			denied:  []string{"a?b:c,d", "a?b:c,de"},
		},
		{
			name:    "space and non-ASCII letters",
			grantNS: "a b ünï",
			allowed: []string{"a b ünï"},
			denied:  []string{"a b", "a b uni"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			live, reloaded := grantNamespaceToMember(t, tt.grantNS)

			for label, pdp := range map[string]*authz.PDP{"live": live, "reloaded": reloaded} {
				for _, ns := range tt.allowed {
					assert.Truef(t, pdp.HasNamespace(namespaceNamesMember, ns, domain.ActionRead),
						"%s: grant %q must reach namespace %q", label, tt.grantNS, ns)
				}

				for _, ns := range tt.denied {
					assert.Falsef(t, pdp.HasNamespace(namespaceNamesMember, ns, domain.ActionRead),
						"%s: grant %q must not reach namespace %q", label, tt.grantNS, ns)
				}

				assert.Equalf(t, authz.NewDomainSet(tt.grantNS),
					pdp.EffectiveNamespaces(namespaceNamesMember, domain.ActionRead),
					"%s: effective namespaces", label)
			}
		})
	}
}
