package domain_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestNamespace_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		ns      domain.Namespace
		wantErr string
	}{
		{
			name: "valid namespace",
			ns: domain.Namespace{
				Name:        "default",
				DisplayName: "Default Namespace",
			},
		},
		{
			name: "name with upper case and spaces is valid",
			ns: domain.Namespace{
				Name: "Invalid Name",
			},
		},
		{
			name: "Unicode name with punctuation is valid",
			ns: domain.Namespace{
				Name: " ünï:" + string([]rune{0x65e5, 0x672c}) + "*% ", // " ünï:日本*% "
			},
		},
		{
			name: "name far beyond the storage limit passes domain validation",
			ns: domain.Namespace{
				Name: strings.Repeat("a", 20*1024),
			},
		},
		{
			name:    "empty name",
			ns:      domain.Namespace{},
			wantErr: "validation: name: name is required",
		},
		{
			name: "name with slash",
			ns: domain.Namespace{
				Name: "a/b",
			},
			wantErr: `validation: name: name must not contain "/"`,
		},
		{
			name: "wildcard name",
			ns: domain.Namespace{
				Name: "*",
			},
			wantErr: `validation: name: name must not be "*"`,
		},
		{
			name: "dot-dot name",
			ns: domain.Namespace{
				Name: "..",
			},
			wantErr: `validation: name: name must not be "." or ".."`,
		},
		{
			name: "display name too long",
			ns: domain.Namespace{
				Name:        "default",
				DisplayName: strings.Repeat("a", 129),
			},
			wantErr: "display name must be at most 128 characters",
		},
		{
			name: "display name at max length",
			ns: domain.Namespace{
				Name:        "default",
				DisplayName: strings.Repeat("a", 128),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.ns.Validate()

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.True(t, domain.IsValidationError(err))

				return
			}

			require.NoError(t, err)
		})
	}
}
