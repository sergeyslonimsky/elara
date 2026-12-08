package service

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/core/di"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/service/auth/casbin"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
)

type Managers struct {
	Adapters     *Adapters
	Services     *Services
	V2Handlers   *V2Handlers
	EtcdHandlers *EtcdHandlers
	// EtcdAuth is how the etcd port admits callers, derived once from the
	// configuration for both the handlers and the interceptor.
	EtcdAuth EtcdAuth

	// Plural aliases for plural naming consistency
	Enforcer *casbin.Enforcer
	Sessions *sessions.Service
}

// NewServiceManager satisfies di.ServicesInit. The returned di.Rollback is
// invoked by di.NewContainer only when this function also returns an error —
// it undoes a partial construction and is discarded on success. Normal
// shutdown is separate: cmd/service registers Adapters as an app resource.
func NewServiceManager(
	ctx context.Context,
	cfg config.Config,
) (*Managers, di.Rollback, error) {
	adapters, err := NewAdapters(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("create adapters: %w", err)
	}

	enforcer, err := casbin.NewEnforcer(adapters.AuthPolicy)
	if err != nil {
		_ = adapters.Shutdown(ctx)

		return nil, nil, fmt.Errorf("create enforcer: %w", err)
	}

	sessionSvc := newSessionService(adapters)

	services, err := NewServices(ctx, adapters, cfg, enforcer, sessionSvc)
	if err != nil {
		_ = adapters.Shutdown(ctx)

		return nil, nil, fmt.Errorf("create services: %w", err)
	}

	handlers := NewV2Handlers(services, sessionSvc, cfg)
	etcdSettings := EtcdSettingsFromConfig(cfg)
	etcdHandlers := NewEtcdHandlers(adapters, services, etcdSettings)

	mgrs := &Managers{
		Adapters:     adapters,
		Services:     services,
		V2Handlers:   handlers,
		EtcdHandlers: etcdHandlers,
		EtcdAuth:     etcdSettings.Auth,
		Enforcer:     enforcer,
		Sessions:     sessionSvc,
	}

	cleanup := func(ctx context.Context) error {
		return adapters.Shutdown(ctx)
	}

	return mgrs, cleanup, nil
}

// NewManagers is a legacy-compatibility helper for NewServiceManager.
func NewManagers(
	ctx context.Context,
	cfg config.Config,
	a *Adapters,
) (*Managers, error) {
	enforcer, err := casbin.NewEnforcer(a.AuthPolicy)
	if err != nil {
		return nil, fmt.Errorf("create enforcer: %w", err)
	}

	return &Managers{
		Enforcer: enforcer,
		Sessions: newSessionService(a),
	}, nil
}

// newSessionService wires the bbolt session/event repos and the txm-backed
// sessions.Service.
func newSessionService(a *Adapters) *sessions.Service {
	return sessions.New(
		a.SessionRepo,
		a.SessionEventRepo,
		sessions.RealClock{},
	)
}
