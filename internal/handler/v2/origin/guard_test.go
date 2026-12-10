package origin_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/handler/v2/origin"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/sessions"
)

func TestGuard_Wrap(t *testing.T) {
	t.Parallel()

	const (
		ownHost   = "elara.example.com"
		ownOrigin = "http://elara.example.com"
		crossSite = "https://evil.example.com"
	)

	tests := []struct {
		name       string
		method     string
		host       string
		cookie     bool
		headers    map[string]string
		wantStatus int
	}{
		{
			name:       "cross-origin POST with session cookie is refused",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": crossSite},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "same-origin POST with session cookie passes",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": ownOrigin},
			wantStatus: http.StatusOK,
		},
		{
			name:       "allow-listed origin POST with session cookie passes",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": "https://allowed.example.com"},
			wantStatus: http.StatusOK,
		},
		{
			name:       "allow-listed origin matches after normalization",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": "HTTPS://Allowed.Example.com:443"},
			wantStatus: http.StatusOK,
		},
		{
			name:       "bearer-only POST without cookie or origin passes",
			method:     http.MethodPost,
			headers:    map[string]string{"Authorization": "Bearer x"},
			wantStatus: http.StatusOK,
		},
		{
			name:       "cross-origin POST without session cookie passes",
			method:     http.MethodPost,
			headers:    map[string]string{"Origin": crossSite},
			wantStatus: http.StatusOK,
		},
		{
			name:       "POST with session cookie and neither origin nor referer passes",
			method:     http.MethodPost,
			cookie:     true,
			wantStatus: http.StatusOK,
		},
		{
			name:       "cross-origin referer with session cookie and no origin is refused",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Referer": crossSite + "/attack.html"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "same-origin referer with session cookie passes",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Referer": ownOrigin + "/ui/configs?ns=default"},
			wantStatus: http.StatusOK,
		},
		{
			name:       "origin wins over a same-origin referer",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": crossSite, "Referer": ownOrigin + "/"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "GET with session cookie cross-origin passes",
			method:     http.MethodGet,
			cookie:     true,
			headers:    map[string]string{"Origin": crossSite},
			wantStatus: http.StatusOK,
		},
		{
			name:       "OPTIONS with session cookie cross-origin passes",
			method:     http.MethodOptions,
			cookie:     true,
			headers:    map[string]string{"Origin": crossSite},
			wantStatus: http.StatusOK,
		},
		{
			name:       "DELETE with session cookie cross-origin is refused",
			method:     http.MethodDelete,
			cookie:     true,
			headers:    map[string]string{"Origin": crossSite},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "opaque origin null with session cookie is refused",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": "null"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "sibling subdomain with session cookie is refused",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": "http://other.elara.example.com"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "same host on another scheme is refused",
			method:     http.MethodPost,
			cookie:     true,
			headers:    map[string]string{"Origin": "https://elara.example.com"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:   "same origin behind a TLS-terminating proxy passes",
			method: http.MethodPost,
			cookie: true,
			headers: map[string]string{
				"X-Forwarded-Proto": "https",
				"Origin":            "https://elara.example.com",
			},
			wantStatus: http.StatusOK,
		},
		{
			name:   "forwarded host is the own origin",
			method: http.MethodPost,
			host:   "elara-svc:8080",
			cookie: true,
			headers: map[string]string{
				"X-Forwarded-Proto": "https",
				"X-Forwarded-Host":  "elara.example.com",
				"Origin":            "https://elara.example.com",
			},
			wantStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var called atomic.Bool

			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called.Store(true)
				w.WriteHeader(http.StatusOK)
			})

			h := origin.NewGuard([]string{"https://allowed.example.com", "not an origin"}).Wrap(next)

			r := httptest.NewRequestWithContext(t.Context(), tt.method, "/elara.config.v1.ConfigService/Update", nil)
			r.Host = ownHost

			if tt.host != "" {
				r.Host = tt.host
			}

			if tt.cookie {
				r.AddCookie(&http.Cookie{Name: sessions.CookieName, Value: "session-id"})
			}

			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}

			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)

			assert.Equal(t, tt.wantStatus, w.Code)

			if tt.wantStatus == http.StatusForbidden {
				assert.False(t, called.Load(), "next handler must not run on a refused request")
				assert.Equal(t, "text/plain; charset=utf-8", w.Header().Get("Content-Type"))
				assert.Equal(t, "cross-origin request refused\n", w.Body.String())

				return
			}

			assert.True(t, called.Load(), "next handler must run on an allowed request")
		})
	}
}
