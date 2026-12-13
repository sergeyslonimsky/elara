package di

import (
	"context"
	"fmt"

	coreconfig "github.com/eidon-go/core/config"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/di/service"
)

// Container is the configuration and the services built from it.
type Container struct {
	Config   config.Config
	Services *service.Managers
}

// LoadContainer reads the configuration, then builds the services from it.
// opts add configuration sources (see config.LocalFileOptions). If building
// the services fails, whatever they had acquired is released before the error
// is returned; on success the caller owns Services.Adapters.
func LoadContainer(ctx context.Context, opts ...coreconfig.Option) (*Container, error) {
	cfg, err := config.NewConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("init config: %w", err)
	}

	services, err := service.NewServiceManager(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("init services: %w", err)
	}

	return &Container{Config: cfg, Services: services}, nil
}
