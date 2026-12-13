package domain_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// RFC 7636, appendix B.
const (
	rfcVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	rfcChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

func TestValidateCLIRedirectURI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "ipv4 loopback", raw: "http://127.0.0.1:53682/callback"},
		{name: "ipv6 loopback", raw: "http://[::1]:53682/callback"},
		{name: "localhost", raw: "http://localhost:53682/callback"},
		{name: "lowest port", raw: "http://127.0.0.1:1/callback"},
		{name: "highest port", raw: "http://127.0.0.1:65535/callback"},
		{
			name:    "https loopback",
			raw:     "https://127.0.0.1:53682/callback",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "remote host",
			raw:     "http://evil.example.com:53682/callback",
			wantErr: "validation: redirect_uri: host must be 127.0.0.1, [::1] or localhost",
		},
		{
			name:    "remote host under a loopback-looking name",
			raw:     "http://127.0.0.1.evil.example.com:53682/callback",
			wantErr: "validation: redirect_uri: host must be 127.0.0.1, [::1] or localhost",
		},
		{
			name:    "https remote host",
			raw:     "https://evil.example.com/callback",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "other path",
			raw:     "http://127.0.0.1:53682/steal",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "trailing slash",
			raw:     "http://127.0.0.1:53682/callback/",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "no port",
			raw:     "http://127.0.0.1/callback",
			wantErr: "validation: redirect_uri: must carry an explicit port",
		},
		{
			name:    "port zero",
			raw:     "http://127.0.0.1:0/callback",
			wantErr: "validation: redirect_uri: must carry an explicit port",
		},
		{
			name:    "port out of range",
			raw:     "http://127.0.0.1:70000/callback",
			wantErr: "validation: redirect_uri: must carry an explicit port",
		},
		{
			name:    "userinfo",
			raw:     "http://user:pass@127.0.0.1:53682/callback",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "query",
			raw:     "http://127.0.0.1:53682/callback?x=1",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "fragment",
			raw:     "http://127.0.0.1:53682/callback#frag",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "opaque url",
			raw:     "http:127.0.0.1:53682/callback",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
		{
			name:    "garbage",
			raw:     "://not a url",
			wantErr: "validation: redirect_uri: not a valid URL",
		},
		{
			name:    "non-numeric port",
			raw:     "http://127.0.0.1:abc/callback",
			wantErr: "validation: redirect_uri: not a valid URL",
		},
		{
			name:    "empty",
			raw:     "",
			wantErr: "validation: redirect_uri: must be http://<loopback>:<port>/callback",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := domain.ValidateCLIRedirectURI(tt.raw)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.True(t, domain.IsValidationError(err))

				return
			}

			require.NoError(t, err)
		})
	}
}

func TestValidatePKCEChallenge(t *testing.T) {
	t.Parallel()

	const wantErr = "validation: code_challenge: must be an unpadded base64url SHA-256 digest"

	tests := []struct {
		name      string
		challenge string
		wantErr   string
	}{
		{name: "rfc 7636 challenge", challenge: rfcChallenge},
		{name: "empty", challenge: "", wantErr: wantErr},
		{name: "too short", challenge: rfcChallenge[:42], wantErr: wantErr},
		{name: "too long", challenge: rfcChallenge + "A", wantErr: wantErr},
		{name: "padded", challenge: rfcChallenge[:42] + "=", wantErr: wantErr},
		{name: "standard base64 alphabet", challenge: "+" + rfcChallenge[1:], wantErr: wantErr},
		{name: "plain verifier is not a challenge", challenge: rfcVerifier + "x", wantErr: wantErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := domain.ValidatePKCEChallenge(tt.challenge)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				assert.True(t, domain.IsValidationError(err))

				return
			}

			require.NoError(t, err)
		})
	}
}

func TestPKCEChallengeS256(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		verifier string
		want     string
	}{
		{name: "rfc 7636 appendix b vector", verifier: rfcVerifier, want: rfcChallenge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := domain.PKCEChallengeS256(tt.verifier)

			assert.Equal(t, tt.want, got)
			require.NoError(t, domain.ValidatePKCEChallenge(got))
		})
	}
}

func TestVerifyPKCE(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		verifier  string
		challenge string
		want      bool
	}{
		{name: "match", verifier: rfcVerifier, challenge: rfcChallenge, want: true},
		{
			name:      "longest verifier matches its own challenge",
			verifier:  strings.Repeat("a", 128),
			challenge: domain.PKCEChallengeS256(strings.Repeat("a", 128)),
			want:      true,
		},
		{name: "mismatch", verifier: rfcVerifier, challenge: domain.PKCEChallengeS256(rfcVerifier + "x")},
		{name: "empty challenge", verifier: rfcVerifier, challenge: ""},
		{
			name:      "verifier too short",
			verifier:  rfcVerifier[:42],
			challenge: domain.PKCEChallengeS256(rfcVerifier[:42]),
		},
		{
			name:      "verifier too long",
			verifier:  strings.Repeat("a", 129),
			challenge: domain.PKCEChallengeS256(strings.Repeat("a", 129)),
		},
		{
			name:      "verifier with invalid chars",
			verifier:  rfcVerifier[:42] + "+",
			challenge: domain.PKCEChallengeS256(rfcVerifier[:42] + "+"),
		},
		{name: "empty verifier", verifier: "", challenge: domain.PKCEChallengeS256("")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, domain.VerifyPKCE(tt.verifier, tt.challenge))
		})
	}
}
