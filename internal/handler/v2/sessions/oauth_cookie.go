package sessions

import "net/http"

// OAuth bootstrap cookies carry the OIDC state + nonce values between
// OIDCLogin (sets) and OIDCCallback (reads). Both are short-lived,
// single-use, and scoped Path=/ so the browser delivers them to the
// ConnectRPC callback endpoint regardless of the URL prefix.
const (
	OAuthStateCookieName = "elara_oauth_state"
	OAuthNonceCookieName = "elara_oauth_nonce"
)

// OAuthCookieMaxAge bounds how long a login round-trip through the identity
// provider may take. A state value that outlives the login it was minted for
// is only useful to someone replaying it.
const OAuthCookieMaxAge = 600

// SetOAuthStateCookie writes the OIDC state cookie with the same security
// posture as SetSessionCookie: HttpOnly + SameSite=Lax + Path=/. The
// `secure` flag MUST be threaded through from handler.secureCookie so
// HTTP-only dev environments don't have their state cookies silently
// rejected by the browser. Hard-coding Secure: true here was the source
// of Bug A — the OIDC callback then failed with "missing state cookie"
// on http://localhost without anyone realising the bootstrap cookie
// never arrived.
func SetOAuthStateCookie(header http.Header, value string, secure bool) {
	writeOAuthCookie(header, OAuthStateCookieName, value, OAuthCookieMaxAge, secure)
}

// SetOAuthNonceCookie writes the OIDC nonce cookie. See SetOAuthStateCookie
// for the security posture and the `secure` contract.
func SetOAuthNonceCookie(header http.Header, value string, secure bool) {
	writeOAuthCookie(header, OAuthNonceCookieName, value, OAuthCookieMaxAge, secure)
}

// ClearOAuthCookies expires both bootstrap cookies. The callback calls it on
// every outcome so a state value is consumed by its first use.
func ClearOAuthCookies(header http.Header, secure bool) {
	for _, name := range []string{OAuthStateCookieName, OAuthNonceCookieName} {
		writeOAuthCookie(header, name, "", -1, secure)
	}
}

// writeOAuthCookie is the single chokepoint for OAuth bootstrap cookie
// construction. Keeping the struct literal here means any future security
// hardening (SameSite=Strict, __Host- prefix, etc.) lands in one place.
func writeOAuthCookie(header http.Header, name, value string, maxAge int, secure bool) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		Path:     "/",
		MaxAge:   maxAge,
	}
	header.Add(setCookieHeader, cookie.String())
}
