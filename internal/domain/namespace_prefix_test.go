package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestNamespacePrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		ns        string
		wantStart string
		wantEnd   string
	}{
		{name: "plain namespace", ns: "prod", wantStart: "/prod/", wantEnd: "/prod0"},
		{name: "one-letter namespace", ns: "a", wantStart: "/a/", wantEnd: "/a0"},
		{name: "namespace with a dash", ns: "team-a", wantStart: "/team-a/", wantEnd: "/team-a0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			start, end := domain.NamespacePrefix(tt.ns)
			assert.Equal(t, []byte(tt.wantStart), start)
			assert.Equal(t, []byte(tt.wantEnd), end)

			// The range a role advertises for ns is exactly what the
			// authorizer confines to ns: the two must never drift apart.
			kr, err := domain.NewKeyRange(start, end)
			require.NoError(t, err)

			got, ok := kr.Namespace()
			require.True(t, ok, "the advertised range must be confined to %q", tt.ns)
			assert.Equal(t, tt.ns, got)
		})
	}
}

func TestNamespaceFromResource(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		resource string
		want     string
		wantOK   bool
	}{
		{name: "namespace resource", resource: "namespace:prod", want: "prod", wantOK: true},
		{name: "round trip of NamespaceResource", resource: domain.NamespaceResource("dev"), want: "dev", wantOK: true},
		{name: "empty name", resource: "namespace:", wantOK: false},
		{name: "every namespace", resource: domain.DomainAll, wantOK: false},
		{name: "group resource", resource: "group:x", wantOK: false},
		{name: "bare name", resource: "prod", wantOK: false},
		{name: "empty", resource: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := domain.NamespaceFromResource(tt.resource)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSuperAdminPermission(t *testing.T) {
	t.Parallel()

	assert.Equal(t,
		domain.Permission{Object: domain.ObjectAll, Action: domain.ActionAll, Domain: domain.DomainAll},
		domain.SuperAdminPermission())
}
