package origin

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{name: "http origin", raw: "http://elara.example.com", want: "http://elara.example.com", wantOK: true},
		{name: "https origin", raw: "https://elara.example.com", want: "https://elara.example.com", wantOK: true},
		{
			name:   "uppercase is lowered",
			raw:    "HTTPS://Elara.Example.COM",
			want:   "https://elara.example.com",
			wantOK: true,
		},
		{
			name:   "default http port dropped",
			raw:    "http://elara.example.com:80",
			want:   "http://elara.example.com",
			wantOK: true,
		},
		{
			name:   "default https port dropped",
			raw:    "https://elara.example.com:443",
			want:   "https://elara.example.com",
			wantOK: true,
		},
		{
			name:   "https port on http is kept",
			raw:    "http://elara.example.com:443",
			want:   "http://elara.example.com:443",
			wantOK: true,
		},
		{
			name:   "non-default port kept",
			raw:    "https://elara.example.com:8443",
			want:   "https://elara.example.com:8443",
			wantOK: true,
		},
		{
			name:   "path, query and fragment dropped",
			raw:    "https://elara.example.com/ui/configs?x=1#top",
			want:   "https://elara.example.com",
			wantOK: true,
		},
		{
			name:   "surrounding spaces trimmed",
			raw:    "  https://elara.example.com  ",
			want:   "https://elara.example.com",
			wantOK: true,
		},
		{name: "opaque origin null", raw: "null"},
		{name: "ftp scheme", raw: "ftp://elara.example.com"},
		{name: "empty", raw: ""},
		{name: "no scheme", raw: "elara.example.com"},
		{name: "garbage", raw: "://%%%"},
		{name: "scheme without host", raw: "https://"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := normalize(tt.raw)

			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestOwnOrigin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		host    string
		tls     bool
		headers map[string]string
		want    string
	}{
		{name: "plain http", host: "elara.example.com", want: "http://elara.example.com"},
		{name: "tls", host: "elara.example.com", tls: true, want: "https://elara.example.com"},
		{name: "host is lowered", host: "Elara.Example.COM:8080", want: "http://elara.example.com:8080"},
		{name: "default http port in host dropped", host: "elara.example.com:80", want: "http://elara.example.com"},
		{
			name: "default https port in host dropped",
			host: "elara.example.com:443",
			tls:  true,
			want: "https://elara.example.com",
		},
		{name: "non-default port kept", host: "localhost:8080", want: "http://localhost:8080"},
		{
			name:    "x-forwarded-proto https overrides plain http",
			host:    "elara.example.com",
			headers: map[string]string{"X-Forwarded-Proto": "https"},
			want:    "https://elara.example.com",
		},
		{
			name:    "x-forwarded-proto http overrides tls",
			host:    "elara.example.com",
			tls:     true,
			headers: map[string]string{"X-Forwarded-Proto": "http"},
			want:    "http://elara.example.com",
		},
		{
			name:    "x-forwarded-proto is case-insensitive",
			host:    "elara.example.com",
			headers: map[string]string{"X-Forwarded-Proto": "HTTPS"},
			want:    "https://elara.example.com",
		},
		{
			name:    "unknown x-forwarded-proto ignored",
			host:    "elara.example.com",
			headers: map[string]string{"X-Forwarded-Proto": "wss"},
			want:    "http://elara.example.com",
		},
		{
			name:    "x-forwarded-host overrides host",
			host:    "elara-svc:8080",
			headers: map[string]string{"X-Forwarded-Host": "elara.example.com"},
			want:    "http://elara.example.com",
		},
		{
			name: "first comma-separated forwarded values win",
			host: "elara-svc:8080",
			headers: map[string]string{
				"X-Forwarded-Proto": " https , http",
				"X-Forwarded-Host":  " Elara.Example.com:443 , proxy.internal",
			},
			want: "https://elara.example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
			r.Host = tt.host

			if tt.tls {
				r.TLS = &tls.ConnectionState{}
			}

			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}

			assert.Equal(t, tt.want, ownOrigin(r))
		})
	}
}
