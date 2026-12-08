package config_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
)

// TestNewConfig_EtcdAdvertiseURLs drives the loader with environment
// variables; t.Setenv panics under t.Parallel, hence the serial cases.
func TestNewConfig_EtcdAdvertiseURLs(t *testing.T) {
	host, err := os.Hostname()
	require.NoError(t, err)

	tests := []struct {
		name    string
		urls    string
		port    string
		want    []string
		wantErr error
	}{
		{
			name: "unset is this host on the etcd port",
			want: []string{"http://" + host + ":2379"},
		},
		{
			name: "unset follows a configured port",
			port: "12379",
			want: []string{"http://" + host + ":12379"},
		},
		{
			name: "a comma-separated list is trimmed and kept in order",
			urls: " http://elara.prod.svc:2379 ,https://etcd.example.com:443,",
			want: []string{"http://elara.prod.svc:2379", "https://etcd.example.com:443"},
		},
		{
			name:    "a URL without a scheme is rejected",
			urls:    "elara.prod.svc:2379",
			wantErr: config.ErrInvalidAdvertiseURL,
		},
		{
			name:    "a scheme clients cannot dial is rejected",
			urls:    "unix:///run/elara.sock",
			wantErr: config.ErrInvalidAdvertiseURL,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLIENT_ETCD_ADVERTISE_URLS", tt.urls)
			t.Setenv("CLIENT_ETCD_PORT", tt.port)

			got, err := config.NewConfig(t.Context())
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Client.EtcdAdvertiseURLs)
		})
	}
}
