package main

import (
	"fmt"
	"strings"

	coreotel "github.com/eidon-go/core/contrib/otel"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/di/service"
)

// setupMetrics initialises a Prometheus pull-based MeterProvider and the
// /metrics HTTP handler if cfg.Metrics.Enabled is true. Returns nil (no
// error) when metrics are disabled — callers must check the returned
// value before using it.
func setupMetrics(cfg config.Config) (*service.PrometheusMetrics, error) {
	if !cfg.Metrics.Enabled {
		return nil, nil //nolint:nilnil // "disabled" is a valid non-error outcome
	}

	pm, err := service.NewPrometheusMetrics(cfg.ServiceName, cfg.ServiceVersion)
	if err != nil {
		return nil, fmt.Errorf("init prometheus metrics: %w", err)
	}

	return pm, nil
}

// setupTracing initialises the OpenTelemetry SDK with an OTLP HTTP trace
// exporter when cfg.Tracing.Enabled is true and installs it as the otel
// global, which the HTTP and gRPC servers instrument with. Metrics and logs
// are left off: metrics go via Prometheus pull (see setupMetrics), logs go to
// stdout as JSON and are picked up by the cluster log collector.
//
// When tracing is disabled, the returned Provider exports nothing and the
// globals stay untouched, so the lifecycle registration path stays uniform.
func setupTracing(cfg config.Config) (*coreotel.Provider, error) {
	otelCfg := coreotel.Config{ //nolint:exhaustruct // we intentionally only enable traces
		ServiceName:    cfg.ServiceName,
		ServiceVersion: cfg.ServiceVersion,
		Traces:         cfg.Tracing.Enabled,
	}

	if cfg.Tracing.Enabled {
		otelCfg.Endpoint = otlpEndpointURL(cfg.Tracing.OTLPEndpoint)
	}

	provider, err := coreotel.New(otelCfg)
	if err != nil {
		return nil, fmt.Errorf("otel setup: %w", err)
	}

	if cfg.Tracing.Enabled {
		provider.SetGlobal()
	}

	return provider, nil
}

// otlpEndpointURL accepts the endpoint as a URL ("http://collector:4318") or
// as a bare host:port, which has always meant plain HTTP.
func otlpEndpointURL(endpoint string) string {
	if endpoint == "" || strings.Contains(endpoint, "://") {
		return endpoint
	}

	return "http://" + endpoint
}
