package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOtlpEndpointURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endpoint string
		want     string
	}{
		{
			name: "empty stays empty",
		},
		{
			name:     "bare host:port gets the http scheme",
			endpoint: "collector:4318",
			want:     "http://collector:4318",
		},
		{
			name:     "http URL is kept",
			endpoint: "http://collector:4318",
			want:     "http://collector:4318",
		},
		{
			name:     "https URL with a path is kept",
			endpoint: "https://collector:4318/prefix",
			want:     "https://collector:4318/prefix",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, otlpEndpointURL(tt.endpoint))
		})
	}
}
