package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestValidateNamespaceName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		field   string
		value   string
		wantErr string
	}{
		{
			name:    "empty is refused",
			field:   "name",
			value:   "",
			wantErr: "validation: name: name is required",
		},
		{
			name:    "slash is refused",
			field:   "name",
			value:   "a/b",
			wantErr: `validation: name: name must not contain "/"`,
		},
		{
			name:    "leading slash is refused",
			field:   "scope.namespaces",
			value:   "/a",
			wantErr: `validation: scope.namespaces: scope.namespaces must not contain "/"`,
		},
		{
			name:    "NUL byte is refused",
			field:   "name",
			value:   "a\x00b",
			wantErr: "validation: name: name must not contain NUL bytes",
		},
		{
			name:    "invalid UTF-8 is refused",
			field:   "name",
			value:   "a\xffb",
			wantErr: "validation: name: name must be valid UTF-8",
		},
		{
			name:    "exactly star is refused",
			field:   "namespaces",
			value:   "*",
			wantErr: `validation: namespaces: namespaces must not be "*", which means every namespace`,
		},
		{
			name:    "single dot is refused",
			field:   "name",
			value:   ".",
			wantErr: `validation: name: name must not be "." or ".."`,
		},
		{
			name:    "double dot is refused",
			field:   "name",
			value:   "..",
			wantErr: `validation: name: name must not be "." or ".."`,
		},
		{name: "upper case", field: "name", value: "MyApp"},
		{name: "underscore", field: "name", value: "my_app"},
		{name: "dot inside", field: "name", value: "my.service"},
		{name: "inner space", field: "name", value: "a b"},
		{name: "leading space", field: "name", value: " lead"},
		{name: "trailing space", field: "name", value: "trail "},
		{name: "star inside a longer name", field: "name", value: "a*"},
		{name: "colon and comma", field: "name", value: "a:b,c"},
		{name: "lone percent", field: "name", value: "%"},
		{name: "trailing percent", field: "name", value: "100%"},
		{name: "query and fragment characters", field: "name", value: "?#"},
		{name: "latin with diacritics", field: "name", value: "ünï"},
		{name: "CJK", field: "name", value: string([]rune{0x65e5, 0x672c})}, // 日本
		{name: "three dots", field: "name", value: "..."},
		{name: "backslash", field: "name", value: `a\b`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := domain.ValidateNamespaceName(tt.field, tt.value)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				var ve *domain.ValidationError
				require.ErrorAs(t, err, &ve)
				assert.Equal(t, tt.field, ve.Field)

				return
			}

			require.NoError(t, err)
		})
	}
}
