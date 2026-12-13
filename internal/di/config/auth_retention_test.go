package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
)

// TestNewConfig_AuthRetention reads the auth retention through the real
// config loader, so it drives it with environment variables. t.Setenv mutates
// process state and panics under t.Parallel, hence this test and its cases run
// serially.
func TestNewConfig_AuthRetention(t *testing.T) {
	defaults := config.AuthRetention{
		Sessions: 720 * time.Hour,
		Events:   2160 * time.Hour,
		Interval: time.Hour,
		Batch:    1000,
	}

	tests := []struct {
		name     string
		sessions string
		events   string
		interval string
		batch    string
		want     config.AuthRetention
	}{
		{
			name: "unset takes the defaults",
			want: defaults,
		},
		{
			name:     "configured values are used",
			sessions: "48h",
			events:   "240h",
			interval: "15m",
			batch:    "64",
			want: config.AuthRetention{
				Sessions: 48 * time.Hour,
				Events:   240 * time.Hour,
				Interval: 15 * time.Minute,
				Batch:    64,
			},
		},
		{
			name:     "explicit zero disables, it does not take the default",
			sessions: "0",
			events:   "0",
			want:     config.AuthRetention{Sessions: 0, Events: 0, Interval: time.Hour, Batch: 1000},
		},
		{
			name:     "negative windows disable",
			sessions: "-1h",
			events:   "-24h",
			want:     config.AuthRetention{Sessions: 0, Events: 0, Interval: time.Hour, Batch: 1000},
		},
		{
			name:     "unparseable windows take the defaults",
			sessions: "30d",
			events:   "90d",
			want:     defaults,
		},
		{
			name:     "zero pacing falls back to the defaults",
			interval: "0s",
			batch:    "0",
			want:     defaults,
		},
		{
			name:     "negative pacing falls back to the defaults",
			interval: "-5m",
			batch:    "-3",
			want:     defaults,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AUTH_RETENTION_SESSIONS", tt.sessions)
			t.Setenv("AUTH_RETENTION_EVENTS", tt.events)
			t.Setenv("AUTH_RETENTION_INTERVAL", tt.interval)
			t.Setenv("AUTH_RETENTION_BATCH", tt.batch)

			got, err := config.NewConfig(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.AuthRetention)
		})
	}
}
