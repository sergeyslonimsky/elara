package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	capabilitieshandler "github.com/sergeyslonimsky/elara/internal/handler/v2/capabilities"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/sessions"
)

// mountRecorder collects what V2Routes mounts so the test can serve requests
// through the exact handlers the HTTP server would get.
type mountRecorder struct {
	handlers map[string]http.Handler
}

func (m *mountRecorder) Mount(pattern string, handler http.Handler) {
	m.handlers[pattern] = handler
}

// TestV2Routes_OriginGuard checks that every mounted ConnectRPC service,
// public and private alike, sits behind the Origin check.
func TestV2Routes_OriginGuard(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		origin        string
		wantForbidden bool
	}{
		{name: "cross origin with session cookie is refused", origin: "https://evil.example.com", wantForbidden: true},
		{name: "same origin with session cookie reaches the service", origin: "http://elara.example.com"},
		{name: "allow-listed origin with session cookie reaches the service", origin: "https://ui.example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := &mountRecorder{handlers: map[string]http.Handler{}}
			cfg := config.Config{
				HTTP: config.HTTP{CORS: config.CORS{AllowedOrigins: []string{"https://ui.example.com"}}},
			}

			// Typed-nil service handlers are enough to build the routes; only the
			// Capabilities field is an interface, which connect dereferences.
			handlers := &V2Handlers{Capabilities: capabilitieshandler.New(false, false, false)}

			V2Routes(rec, handlers, nil, nil, cfg)

			require.NotEmpty(t, rec.handlers)

			for pattern, h := range rec.handlers {
				// An unknown procedure: a guarded handler refuses before routing,
				// an admitted request gets the service mux's own 404 without
				// touching the (nil) service implementation.
				r := httptest.NewRequestWithContext(
					t.Context(),
					http.MethodPost,
					pattern+"NoSuchProcedure",
					strings.NewReader("{}"),
				)
				r.Host = "elara.example.com"
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Origin", tt.origin)
				r.AddCookie(&http.Cookie{Name: sessions.CookieName, Value: "session-id"})

				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)

				if tt.wantForbidden {
					assert.Equal(t, http.StatusForbidden, w.Code, pattern)
					assert.Equal(t, "cross-origin request refused\n", w.Body.String(), pattern)

					continue
				}

				assert.NotEqual(t, http.StatusForbidden, w.Code, pattern)
			}
		})
	}
}
