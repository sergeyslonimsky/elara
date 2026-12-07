package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPATConfig_validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     PATConfig
		wantErr string
	}{
		{name: "production defaults", cfg: PATConfig{DefaultTTL: defaultPATTTL, MaxTTL: defaultPATMaxTTL}},
		{name: "default equal to max", cfg: PATConfig{DefaultTTL: 48 * time.Hour, MaxTTL: 48 * time.Hour}},
		{name: "default below max", cfg: PATConfig{DefaultTTL: time.Hour, MaxTTL: 2 * time.Hour}},
		{
			name:    "default above max",
			cfg:     PATConfig{DefaultTTL: 3 * time.Hour, MaxTTL: 2 * time.Hour},
			wantErr: "client.auth.pat.default_ttl exceeds client.auth.pat.max_ttl (3h0m0s > 2h0m0s)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.cfg.validate()

			if tt.wantErr != "" {
				require.ErrorIs(t, err, ErrPATDefaultTTLAboveMax)
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
