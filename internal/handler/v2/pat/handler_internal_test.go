package pat

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPeerHost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		addr string
		want string
	}{
		{name: "ipv4 with port", addr: "10.0.0.1:52344", want: "10.0.0.1"},
		{name: "ipv6 with port", addr: "[2001:db8::1]:443", want: "2001:db8::1"},
		{name: "hostname with port", addr: "client.local:8080", want: "client.local"},
		{name: "ipv4 without port is kept", addr: "10.0.0.1", want: "10.0.0.1"},
		{name: "bare ipv6 without port is kept", addr: "2001:db8::1", want: "2001:db8::1"},
		{name: "empty", addr: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, peerHost(tt.addr))
		})
	}
}
