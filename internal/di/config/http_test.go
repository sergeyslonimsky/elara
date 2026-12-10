package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
)

// TestNewConfig_HTTPAllowedOrigins drives the loader with environment
// variables; t.Setenv panics under t.Parallel, hence the serial cases.
func TestNewConfig_HTTPAllowedOrigins(t *testing.T) {
	tests := []struct {
		name    string
		origins string
		want    []string
		errIs   error
		wantErr string
	}{
		{
			name: "unset allows no extra origin",
		},
		{
			name:    "a comma-separated list is kept in order",
			origins: "https://ui.example.com,http://localhost:3000",
			want:    []string{"https://ui.example.com", "http://localhost:3000"},
		},
		{
			name:    "a trailing slash is accepted",
			origins: "https://ui.example.com/",
			want:    []string{"https://ui.example.com/"},
		},
		{
			name:    "an origin without a scheme is rejected",
			origins: "ui.example.com",
			errIs:   config.ErrInvalidAllowedOrigin,
			wantErr: `"ui.example.com"`,
		},
		{
			name:    "an origin with a path is rejected",
			origins: "https://ui.example.com/app",
			errIs:   config.ErrInvalidAllowedOrigin,
			wantErr: `"https://ui.example.com/app"`,
		},
		{
			name:    "a non-http scheme is rejected",
			origins: "ftp://ui.example.com",
			errIs:   config.ErrInvalidAllowedOrigin,
			wantErr: `"ftp://ui.example.com"`,
		},
		{
			name:    "an origin with a query is rejected",
			origins: "https://ui.example.com?x=1",
			errIs:   config.ErrInvalidAllowedOrigin,
			wantErr: `"https://ui.example.com?x=1"`,
		},
		{
			name:    "an origin with a fragment is rejected",
			origins: "https://ui.example.com#top",
			errIs:   config.ErrInvalidAllowedOrigin,
			wantErr: `"https://ui.example.com#top"`,
		},
		{
			name:    "the opaque origin null is rejected",
			origins: "null",
			errIs:   config.ErrInvalidAllowedOrigin,
			wantErr: `"null"`,
		},
		{
			name:    "one bad entry fails the whole list",
			origins: "https://ui.example.com,ui2.example.com",
			errIs:   config.ErrInvalidAllowedOrigin,
			wantErr: `"ui2.example.com"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HTTP_CORS_ALLOWED_ORIGINS", tt.origins)

			got, err := config.NewConfig(t.Context())
			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got.HTTP.CORS.AllowedOrigins)
		})
	}
}
