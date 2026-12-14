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
	const defaultFragmentBytes = 2 << 20

	tests := []struct {
		name          string
		interval      string
		fragmentBytes string
		want          config.Watch
	}{
		{
			name: "unset uses etcd's defaults",
			want: config.Watch{
				ProgressNotifyInterval: 10 * time.Minute,
				FragmentBytes:          defaultFragmentBytes,
			},
		},
		{
			name:     "configured interval is used",
			interval: "30s",
			want: config.Watch{
				ProgressNotifyInterval: 30 * time.Second,
				FragmentBytes:          defaultFragmentBytes,
			},
		},
		{
			name:     "non-positive interval falls back to the default",
			interval: "0s",
			want: config.Watch{
				ProgressNotifyInterval: 10 * time.Minute,
				FragmentBytes:          defaultFragmentBytes,
			},
		},
		{
			name:          "configured fragment size is used",
			fragmentBytes: "4096",
			want: config.Watch{
				ProgressNotifyInterval: 10 * time.Minute,
				FragmentBytes:          4096,
			},
		},
		{
			name:          "zero fragment size falls back to the default",
			fragmentBytes: "0",
			want: config.Watch{
				ProgressNotifyInterval: 10 * time.Minute,
				FragmentBytes:          defaultFragmentBytes,
			},
		},
		{
			name:          "negative fragment size falls back to the default",
			fragmentBytes: "-1",
			want: config.Watch{
				ProgressNotifyInterval: 10 * time.Minute,
				FragmentBytes:          defaultFragmentBytes,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("WATCH_PROGRESSNOTIFY_INTERVAL", tt.interval)
			t.Setenv("WATCH_FRAGMENT_BYTES", tt.fragmentBytes)

			got, err := config.NewConfig(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Watch)
		})
	}
}
