package v2_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	v2 "github.com/sergeyslonimsky/elara/internal/handler/v2"
)

func TestClientIP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		xff  []string
		peer string
		want string
	}{
		{
			name: "first forwarded address wins",
			xff:  []string{"203.0.113.7, 10.0.0.2"},
			peer: "10.0.0.9:443",
			want: "203.0.113.7",
		},
		{name: "single forwarded address", xff: []string{"203.0.113.7"}, peer: "10.0.0.9:443", want: "203.0.113.7"},
		{
			name: "spaces are trimmed",
			xff:  []string{"  203.0.113.7 ,10.0.0.2"},
			peer: "10.0.0.9:443",
			want: "203.0.113.7",
		},
		{
			name: "forwarded ipv4 with port",
			xff:  []string{"203.0.113.7:51234"},
			peer: "10.0.0.9:443",
			want: "203.0.113.7",
		},
		{name: "forwarded ipv6", xff: []string{"2001:db8::7"}, peer: "10.0.0.9:443", want: "2001:db8::7"},
		{
			name: "forwarded ipv6 with port",
			xff:  []string{"[2001:db8::7]:51234"},
			peer: "10.0.0.9:443",
			want: "2001:db8::7",
		},
		{
			name: "only the first header line counts",
			xff:  []string{"203.0.113.7", "198.51.100.1"},
			peer: "10.0.0.9:443",
			want: "203.0.113.7",
		},
		{
			name: "garbage header falls back to the peer",
			xff:  []string{"unknown"},
			peer: "10.0.0.9:443",
			want: "10.0.0.9",
		},
		{
			name: "empty first value falls back to the peer",
			xff:  []string{", 203.0.113.7"},
			peer: "10.0.0.9:443",
			want: "10.0.0.9",
		},
		{name: "no header: peer ipv4 without port", peer: "10.0.0.1:52344", want: "10.0.0.1"},
		{name: "no header: peer ipv6 without port", peer: "[2001:db8::1]:443", want: "2001:db8::1"},
		{name: "no header: peer without port is kept", peer: "10.0.0.1", want: "10.0.0.1"},
		{name: "nothing known", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			header := http.Header{}
			for _, v := range tt.xff {
				header.Add("X-Forwarded-For", v)
			}

			assert.Equal(t, tt.want, v2.ClientIP(header, tt.peer))
		})
	}
}
