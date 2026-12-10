// Package origin refuses state-changing browser requests that another site
// made on behalf of a signed-in user.
//
// The session cookie is SameSite=Lax, which keeps it off cross-site
// sub-requests but still sends it from sibling subdomains (same site,
// different origin). The guard closes that gap by comparing the Origin of
// every unsafe request that carries the session cookie with the server's own
// origin and an operator allow-list.
package origin

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/handler/v2/sessions"
)

const (
	forbiddenBody = "cross-origin request refused\n"

	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// Guard is an HTTP middleware enforcing the Origin check.
type Guard struct {
	allowed map[string]struct{}
}

// NewGuard returns a Guard admitting, besides the server's own origin, every
// origin in allowed (absolute http or https URLs, e.g. https://ui.example.com).
// Entries that do not parse as an origin are ignored; configuration
// validation rejects them before this point.
func NewGuard(allowed []string) *Guard {
	g := &Guard{allowed: make(map[string]struct{}, len(allowed))}

	for _, raw := range allowed {
		if o, ok := normalize(raw); ok {
			g.allowed[o] = struct{}{}
		}
	}

	return g
}

// Wrap returns next guarded by the Origin check.
func (g *Guard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.allows(r) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(forbiddenBody))

			return
		}

		next.ServeHTTP(w, r)
	})
}

// allows reports whether r may proceed.
//
// Only unsafe methods carrying the session cookie are checked: a request
// without the cookie (a CLI using a Bearer session, a login form) has no
// ambient credential another site could ride on.
//
// When the browser sends no Origin the Referer's origin stands in for it.
// When neither is present the request is allowed: every browser in use sends
// Origin on a cross-origin POST, so a request without both comes from a
// non-browser client, which cannot be driven by another site.
func (g *Guard) allows(r *http.Request) bool {
	if isSafeMethod(r.Method) || !hasSessionCookie(r) {
		return true
	}

	source, present := requestSource(r)
	if !present {
		return true
	}

	o, ok := normalize(source)
	if !ok {
		return false
	}

	if o == ownOrigin(r) {
		return true
	}

	_, listed := g.allowed[o]

	return listed
}

// normalize reduces raw to the scheme://host[:port] form used for
// comparison: lowercase, default port dropped, path ignored. It reports
// false for anything that is not an absolute http or https URL, including
// the opaque origin "null".
func normalize(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", false
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != schemeHTTP && scheme != schemeHTTPS {
		return "", false
	}

	return scheme + "://" + hostWithoutDefaultPort(scheme, u.Host), true
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func hasSessionCookie(r *http.Request) bool {
	_, err := r.Cookie(sessions.CookieName)

	return err == nil
}

// requestSource returns the origin the browser declared, or the Referer
// when Origin is absent, and whether either was present.
func requestSource(r *http.Request) (string, bool) {
	if o := r.Header.Get("Origin"); o != "" {
		return o, true
	}

	if ref := r.Header.Get("Referer"); ref != "" {
		return ref, true
	}

	return "", false
}

// ownOrigin is the origin the browser sees for this server. Like
// v2.ClientIP, it trusts the X-Forwarded-* headers of the ingress Elara is
// meant to run behind. That does not weaken the check: a page on another
// origin cannot set these headers on the victim's request without a CORS
// preflight, which Elara never approves.
func ownOrigin(r *http.Request) string {
	scheme := schemeHTTP
	if r.TLS != nil {
		scheme = schemeHTTPS
	}

	if proto := firstForwarded(r.Header.Get("X-Forwarded-Proto")); proto == schemeHTTP || proto == schemeHTTPS {
		scheme = proto
	}

	host := r.Host
	if fwd := firstForwarded(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		host = fwd
	}

	return scheme + "://" + hostWithoutDefaultPort(scheme, host)
}

func firstForwarded(v string) string {
	first, _, _ := strings.Cut(v, ",")

	return strings.ToLower(strings.TrimSpace(first))
}

func hostWithoutDefaultPort(scheme, host string) string {
	host = strings.ToLower(host)

	switch {
	case scheme == schemeHTTP && strings.HasSuffix(host, ":80"):
		return strings.TrimSuffix(host, ":80")
	case scheme == schemeHTTPS && strings.HasSuffix(host, ":443"):
		return strings.TrimSuffix(host, ":443")
	default:
		return host
	}
}
