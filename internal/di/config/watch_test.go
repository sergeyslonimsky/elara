package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
)

// TestNewConfig_Watch drives the loader with environment variables; t.Setenv
// panics under t.Parallel, hence the serial cases.
func TestNewConfig_Watch(t *testing.T) {
	tests := []struct {
		name     string
		interval string
		want     config.Watch
	}{
		{
			name: "unset uses etcd's default",
			want: config.Watch{ProgressNotifyInterval: 10 * time.Minute},
		},
		{
			name:     "configured interval is used",
			interval: "30s",
			want:     config.Watch{ProgressNotifyInterval: 30 * time.Second},
		},
		{
			name:     "non-positive interval falls back to the default",
			interval: "0s",
			want:     config.Watch{ProgressNotifyInterval: 10 * time.Minute},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("WATCH_PROGRESSNOTIFY_INTERVAL", tt.interval)

			got, err := config.NewConfig(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Watch)
		})
	}
}
