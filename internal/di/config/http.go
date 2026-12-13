package config

import (
	"errors"
	"fmt"
	"net/url"

	coreconfig "github.com/eidon-go/core/config"
)

// ErrInvalidAllowedOrigin is returned when an http.cors.allowed_origins entry
// is not an origin a browser could send.
var ErrInvalidAllowedOrigin = errors.New(
	"http.cors.allowed_origins entries must be absolute http:// or https:// origins without a path",
)

// HTTP holds settings of the HTTP port that are not about the server itself.
type HTTP struct {
	CORS CORS
}

// CORS lists the origins, besides Elara's own, whose pages may make
// state-changing requests with a user's session cookie.
type CORS struct {
	AllowedOrigins []string
}

func newHTTPConfig(cfg *coreconfig.Config) HTTP {
	return HTTP{
		CORS: CORS{
			AllowedOrigins: coreconfig.Get[[]string](cfg, "http.cors.allowed_origins"),
		},
	}
}

func (h HTTP) validate() error {
	for _, raw := range h.CORS.AllowedOrigins {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("%w: %q", ErrInvalidAllowedOrigin, raw)
		}
	}

	return nil
}
