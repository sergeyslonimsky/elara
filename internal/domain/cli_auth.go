package domain

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/url"
	"regexp"
	"strconv"
)

const (
	// CLICallbackPath is the only path the CLI's loopback listener serves the
	// login callback on.
	CLICallbackPath = "/callback"

	maxPort = 65535
)

var (
	// RFC 7636: an S256 challenge is the unpadded base64url SHA-256 digest
	// (43 chars); a verifier is 43–128 unreserved characters.
	pkceChallengeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	pkceVerifierRe  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// ValidateCLIRedirectURI accepts only a loopback http URL on an explicit port
// with the path /callback. The code is handed to whatever listens there, so
// anything reachable from another machine would leak it.
func ValidateCLIRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return NewValidationError("redirect_uri", "not a valid URL")
	}

	if !isBareCallbackURL(u) {
		return NewValidationError("redirect_uri", "must be http://<loopback>:<port>/callback")
	}

	switch u.Hostname() {
	case "127.0.0.1", "::1", "localhost":
	default:
		return NewValidationError("redirect_uri", "host must be 127.0.0.1, [::1] or localhost")
	}

	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > maxPort {
		return NewValidationError("redirect_uri", "must carry an explicit port")
	}

	return nil
}

// ValidatePKCEChallenge checks the shape of an S256 code_challenge.
func ValidatePKCEChallenge(challenge string) error {
	if !pkceChallengeRe.MatchString(challenge) {
		return NewValidationError("code_challenge", "must be an unpadded base64url SHA-256 digest")
	}

	return nil
}

// PKCEChallengeS256 derives the S256 code_challenge for a verifier.
func PKCEChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// VerifyPKCE reports whether verifier is well formed and hashes to challenge.
func VerifyPKCE(verifier, challenge string) bool {
	if !pkceVerifierRe.MatchString(verifier) {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(PKCEChallengeS256(verifier)), []byte(challenge)) == 1
}

// isBareCallbackURL reports a plain http URL on the callback path, with
// nothing a listener could be confused by: no credentials, query or fragment.
func isBareCallbackURL(u *url.URL) bool {
	return u.Scheme == "http" && u.Opaque == "" && u.User == nil &&
		u.RawQuery == "" && u.Fragment == "" && u.Path == CLICallbackPath
}
