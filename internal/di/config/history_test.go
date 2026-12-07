package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
)

// TestNewConfig_History reads the retention settings through the real config
// loader, so it drives them with environment variables. t.Setenv mutates
// process state and panics under t.Parallel, hence this test and its cases run
// serially.
func TestNewConfig_History(t *testing.T) {
	tests := []struct {
		name     string
		retain   string
		interval string
		batch    string
		want     config.History
	}{
		{
			name: "unset keeps the whole history at the default pace",
			want: config.History{RetainRevisions: 0, PruneInterval: 5 * time.Minute, PruneBatch: 1000},
		},
		{
			name:     "configured values are used",
			retain:   "500",
			interval: "30s",
			batch:    "64",
			want:     config.History{RetainRevisions: 500, PruneInterval: 30 * time.Second, PruneBatch: 64},
		},
		{
			name:   "negative retain keeps the whole history",
			retain: "-5",
			want:   config.History{RetainRevisions: 0, PruneInterval: 5 * time.Minute, PruneBatch: 1000},
		},
		{
			name:     "non-positive pacing falls back to the defaults",
			retain:   "10",
			interval: "0s",
			batch:    "0",
			want:     config.History{RetainRevisions: 10, PruneInterval: 5 * time.Minute, PruneBatch: 1000},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HISTORY_RETAINREVISIONS", tt.retain)
			t.Setenv("HISTORY_PRUNE_INTERVAL", tt.interval)
			t.Setenv("HISTORY_PRUNE_BATCH", tt.batch)

			got, err := config.NewConfig(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.History)
		})
	}
}
