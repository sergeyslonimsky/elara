package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
)

// TestNewConfig_PAT reads the PAT limits through the real config loader, so
// it drives them with environment variables. t.Setenv mutates process state
// and panics under t.Parallel, hence this test and its cases run serially.
func TestNewConfig_PAT(t *testing.T) {
	tests := []struct {
		name       string
		defaultTTL string
		maxTTL     string
		errIs      error
		want       config.PATConfig
	}{
		{
			name: "unset limits fall back to one month and one year",
			want: config.PATConfig{DefaultTTL: 720 * time.Hour, MaxTTL: 8760 * time.Hour},
		},
		{
			name:       "configured limits are used",
			defaultTTL: "48h",
			maxTTL:     "72h",
			want:       config.PATConfig{DefaultTTL: 48 * time.Hour, MaxTTL: 72 * time.Hour},
		},
		{
			name:   "max below the built-in default lifetime is a startup error",
			maxTTL: "24h",
			errIs:  config.ErrPATDefaultTTLAboveMax,
		},
		{
			name:       "default above max is a startup error",
			defaultTTL: "73h",
			maxTTL:     "72h",
			errIs:      config.ErrPATDefaultTTLAboveMax,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLIENT_AUTH_PAT_DEFAULT_TTL", tt.defaultTTL)
			t.Setenv("CLIENT_AUTH_PAT_MAX_TTL", tt.maxTTL)

			got, err := config.NewConfig(t.Context())

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Client.Auth.PAT)
		})
	}
}
