package config

import (
	"cmp"
	"errors"
	"fmt"
	"time"

	coreconfig "github.com/eidon-go/core/config"
	"github.com/eidon-go/core/contrib/http2"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

type UI struct {
	Server http2.Config
	Auth   UIAuthConfig
}

// UIAuthConfig controls authentication and session management.
type UIAuthConfig struct {
	Enabled   bool
	Type      domain.AuthType
	BasicAuth BasicAuthConfig
	OIDC      OIDCConfig
	Session   SessionConfig
}

// BasicAuthConfig holds the initial admin credentials used when Type == basic-auth.
// On bootstrap, a local user with these credentials is created and added to the
// superadmin group.
type BasicAuthConfig struct {
	Username string
	Password string
}

// OIDCConfig holds OpenID Connect provider settings.
// AdminEmail bootstraps the first superadmin identity for OIDC: the first time
// a user with this email completes the OIDC callback, they are added to the
// superadmin group.
type OIDCConfig struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
	AdminEmail   string
}

// SessionConfig controls session cookie behavior.
type SessionConfig struct {
	// SecureCookie marks the session cookie with the Secure flag.
	// Set to true only when the service is served over HTTPS.
	// On plain HTTP (e.g. local dev) the browser drops Secure cookies per RFC 6265.
	SecureCookie bool
}

var (
	ErrBasicAuthUsernameRequired = errors.New(
		"basic-auth requires ui.auth.basicAuth.username to be set",
	)
	ErrBasicAuthPasswordRequired = errors.New(
		"basic-auth requires ui.auth.basicAuth.password to be set",
	)
	ErrOIDCAdminEmailRequired = errors.New("oidc requires ui.auth.oidc.adminEmail to be set")

	// ErrUIAuthTypeUnrecognized is returned when ui.auth.enabled is true and
	// ui.auth.type is a non-empty value that isn't "oidc", "basic-auth", or
	// "none". An empty value is NOT an error here — Helm's configmap always
	// emits UI_AUTH_TYPE, so "" is the common legitimate case, not a typo.
	ErrUIAuthTypeUnrecognized = errors.New(
		`ui.auth.type must be "oidc", "basic-auth", or "none" (or unset)`,
	)
)

// Validate returns an error if the configuration is invalid.
func (c UIAuthConfig) Validate() error {
	if !c.Enabled {
		return nil
	}

	switch c.Type {
	case domain.AuthTypeBasicAuth:
		if c.BasicAuth.Username == "" {
			return ErrBasicAuthUsernameRequired
		}
		if c.BasicAuth.Password == "" {
			return ErrBasicAuthPasswordRequired
		}
	case domain.AuthTypeOIDC:
		if c.OIDC.AdminEmail == "" {
			return ErrOIDCAdminEmailRequired
		}
	case domain.AuthTypeNone:
		// no admin identity required — passthrough user is seeded at bootstrap
	}

	return nil
}

func newUIConfig(cfg *coreconfig.Config) (UI, error) {
	authType, err := getAuthType(cfg)
	if err != nil {
		return UI{}, err
	}

	ui := UI{
		Server: http2.Config{
			Addr: ":" + coreconfig.GetOrDefault(cfg, "ui.server.port", defaultHTTPPort),
			// Only zero takes the default: a negative value means no timeout.
			ReadTimeout: cmp.Or(
				coreconfig.Get[time.Duration](cfg, "ui.server.readTimeout"),
				defaultFrontendReadTimeout,
			),
			// Streaming-friendly default — see defaultFrontendWriteTimeout.
			WriteTimeout: durOrDefault(
				coreconfig.Get[time.Duration](cfg, "ui.server.writeTimeout"),
				defaultFrontendWriteTimeout,
			),
		},
		Auth: UIAuthConfig{
			Enabled: coreconfig.Get[bool](cfg, "ui.auth.enabled"),
			Type:    authType,
			BasicAuth: BasicAuthConfig{
				Username: coreconfig.Get[string](cfg, "ui.auth.basicAuth.username"),
				Password: coreconfig.Get[string](cfg, "ui.auth.basicAuth.password"),
			},
			OIDC: OIDCConfig{
				IssuerURL:    coreconfig.Get[string](cfg, "ui.auth.oidc.issuerUrl"),
				ClientID:     coreconfig.Get[string](cfg, "ui.auth.oidc.clientId"),
				ClientSecret: coreconfig.Get[string](cfg, "ui.auth.oidc.clientSecret"),
				RedirectURL:  coreconfig.Get[string](cfg, "ui.auth.oidc.redirectUrl"),
				Scopes: stringsOrDefault(
					coreconfig.Get[[]string](cfg, "ui.auth.oidc.scopes"),
					[]string{"openid", "email", "profile"},
				),
				AdminEmail: coreconfig.Get[string](cfg, "ui.auth.oidc.adminEmail"),
			},
			Session: SessionConfig{
				SecureCookie: coreconfig.Get[bool](cfg, "ui.auth.session.secureCookie"),
			},
		},
	}

	if err := ui.Auth.Validate(); err != nil {
		return UI{}, err
	}

	return ui, nil
}

func getAuthType(cfg *coreconfig.Config) (domain.AuthType, error) {
	return resolveAuthType(coreconfig.Get[bool](cfg, "ui.auth.enabled"), coreconfig.Get[string](cfg, "ui.auth.type"))
}

// resolveAuthType is getAuthType's pure logic, split out so it's testable
// without a *coreconfig.Config. When enabled is false, auth is off entirely and the
// raw type string is irrelevant. When enabled is true, an empty raw value
// and "none" both legitimately mean AuthTypeNone (see
// ErrUIAuthTypeUnrecognized's doc comment on why empty must not error); any
// other unrecognized non-empty value is a config mistake (typo) and fails
// fast instead of silently downgrading to no-auth.
func resolveAuthType(enabled bool, raw string) (domain.AuthType, error) {
	if !enabled {
		return domain.AuthTypeNone, nil
	}

	switch raw {
	case "", "none":
		return domain.AuthTypeNone, nil
	case "oidc":
		return domain.AuthTypeOIDC, nil
	case "basic-auth":
		return domain.AuthTypeBasicAuth, nil
	default:
		return "", fmt.Errorf("%w: got %q", ErrUIAuthTypeUnrecognized, raw)
	}
}
