package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestPatsEnabled(t *testing.T) {
	t.Parallel()

	cfg := func(clientAuth, uiAuth bool, authType domain.AuthType) config.Config {
		return config.Config{
			Client: config.Client{Auth: config.ClientAuth{Enabled: clientAuth}},
			UI:     config.UI{Auth: config.UIAuthConfig{Enabled: uiAuth, Type: authType}},
		}
	}

	tests := []struct {
		name string
		cfg  config.Config
		want bool
	}{
		{name: "etcd auth and basic ui auth", cfg: cfg(true, true, domain.AuthTypeBasicAuth), want: true},
		{name: "etcd auth and oidc ui auth", cfg: cfg(true, true, domain.AuthTypeOIDC), want: true},
		{name: "ui auth type none", cfg: cfg(true, true, domain.AuthTypeNone)},
		{name: "ui auth disabled", cfg: cfg(true, false, domain.AuthTypeBasicAuth)},
		{name: "etcd client auth disabled", cfg: cfg(false, true, domain.AuthTypeBasicAuth)},
		{name: "everything disabled", cfg: cfg(false, false, domain.AuthTypeNone)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, patsEnabled(tt.cfg))
		})
	}
}
