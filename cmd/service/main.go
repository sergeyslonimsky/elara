package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	coreapp "github.com/eidon-go/core/app"
	coregrpc "github.com/eidon-go/core/contrib/grpc"
	grpcmiddleware "github.com/eidon-go/core/contrib/grpc/middleware"
	corehttp "github.com/eidon-go/core/contrib/http2"
	httpmiddleware "github.com/eidon-go/core/contrib/http2/middleware"
	coreotel "github.com/eidon-go/core/contrib/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"

	"github.com/sergeyslonimsky/elara/internal/cli"
	"github.com/sergeyslonimsky/elara/internal/di"
	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/di/service"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/ui"
	grpctransport "github.com/sergeyslonimsky/elara/internal/transport/grpc"
	"github.com/sergeyslonimsky/elara/internal/usecase/demo"
	"github.com/sergeyslonimsky/elara/web"
)

const (
	shutdownTimeout = 30 * time.Second

	// metricsPath is where the frontend port serves Prometheus metrics.
	metricsPath = "/metrics"
)

// version, commit, and date are stamped at build time via ldflags (see
// .goreleaser.yaml and the Dockerfile) — e.g.
// -X main.version=v1.2.3 -X main.commit=abc123 -X main.date=2026-01-01.
// Left at these defaults for `go run`/`go build` without ldflags.
var (
	version = "dev"
	//nolint:gochecknoglobals // ldflags injection target, see comment above
	commit = "none"
	//nolint:gochecknoglobals // ldflags injection target, see comment above
	date = "unknown"
)

func main() {
	info := cli.VersionInfo{
		Version:   version,
		Commit:    commit,
		Date:      date,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}

	err := cli.Execute(run, info)
	if errors.Is(err, cli.ErrReported) {
		os.Exit(1)
	}

	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("service exited with error", slog.Any("err", err))
		os.Exit(1)
	}
}

func run() error {
	// Signal-aware ctx shared by the background workers below and app.Run: a
	// shutdown signal stops the workers and starts the app's graceful stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	container, err := di.LoadContainer(ctx, config.LocalFileOptions(os.LookupEnv, config.ElaraHomeDir())...)
	if err != nil {
		return fmt.Errorf("load container: %w", err)
	}

	cfg, svc := container.Config, container.Services
	cfg = withDefaultServiceVersion(cfg)
	setupLogger(cfg)

	// Observability wiring. Both metrics (Prometheus pull) and tracing
	// (OTLP push) are opt-in — operators deploying elara into a cluster
	// without Prometheus Operator / Tempo can leave them off and the
	// service boots cleanly.
	promMetrics, err := setupMetrics(cfg)
	if err != nil {
		return fmt.Errorf("setup metrics: %w", err)
	}

	otelProvider, err := setupTracing(cfg)
	if err != nil {
		return fmt.Errorf("setup tracing: %w", err)
	}

	// Idempotent data-plane seeding (admin user, casbin policies). Runs after
	// the container is wired but before any traffic-serving runners — the
	// container itself stays a pure constructor.
	if err := bootstrap(ctx, svc, cfg); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}

	// Reload Casbin's in-memory model from bbolt. Bootstrap writes p- and
	// g-rules directly through PolicyRepo (it must, because the rules are
	// what the enforcer would otherwise load on construction). On a fresh
	// DB those rules land in bbolt but never enter the enforcer cache that
	// was loaded before bootstrap ran — without this reload the superadmin's
	// (*,*,*) wildcard is invisible until the next process restart, which
	// presents to the operator as "logged in as admin but only see Dashboard".
	if err := svc.Enforcer.LoadPolicy(); err != nil {
		return fmt.Errorf("reload casbin policy after bootstrap: %w", err)
	}

	startWorkers(ctx, svc)

	return serve(ctx, cfg, svc, promMetrics, otelProvider)
}

// startWorkers starts the background workers. They live until ctx is
// cancelled by a shutdown signal.
func startWorkers(ctx context.Context, svc *service.Managers) {
	// Background worker: fan-out webhook delivery. Lives for the lifetime of
	// ctx — app.App's signal handler cancels ctx on shutdown, the dispatcher
	// drains and exits.
	go func() {
		if err := svc.Adapters.WebhookDispatcher.Run(ctx); err != nil {
			// Dispatcher's Run blocks until ctx cancel; non-nil error is
			// logged but doesn't fail the process — Shutdown handles drain.
			_ = err
		}
	}()

	// Background worker: expire leases whose TTL has run out, deleting the keys
	// attached to them. Without it a lease is granted and renewed but never
	// expires, so an etcd client's lock key outlives the session holding it.
	// Run blocks until ctx cancel and returns that cancellation, which is not a
	// failure worth reporting.
	go func() {
		_ = svc.Services.LeaseExpirer.Run(ctx)
	}()

	// Background worker: discard revision history that has left the retention
	// window (history.retainRevisions). Retention is server configuration only;
	// the etcd Compact RPC never deletes. Returns at once when no window is
	// configured, and otherwise blocks until ctx cancel like the sweep above.
	go func() {
		_ = svc.Services.HistoryPruner.Run(ctx)
	}()

	// Background worker: delete sessions long past their end and session and
	// PAT events older than the audit retention (auth.retention.*). Returns at
	// once when both are set to keep everything, and otherwise blocks until ctx
	// cancel like the workers above.
	go func() {
		_ = svc.Services.AuthRetentionPurger.Run(ctx)
	}()
}

// serve runs the servers and every resource under app.App until ctx is
// cancelled or a component fails, then shuts them down.
func serve(
	ctx context.Context,
	cfg config.Config,
	svc *service.Managers,
	promMetrics *service.PrometheusMetrics,
	otelProvider *coreotel.Provider,
) error {
	a := coreapp.New(coreapp.WithShutdownTimeout(shutdownTimeout))

	frontendServer, err := newFrontendServer(a, cfg, svc, promMetrics)
	if err != nil {
		return err
	}

	// The etcd stream interceptor derives each stream's context from the
	// stream itself, which contextcheck cannot follow through grpc.ServerStream.
	etcdServer, err := newEtcdServer(a, cfg, svc) //nolint:contextcheck // see above
	if err != nil {
		return err
	}

	// Components are added in dependency order and shut down in reverse:
	// both servers stop first (concurrently, draining in-flight requests),
	// then the domain resources, then promMetrics, and otelProvider last so
	// the spans recorded while stopping are still exported.
	a.Add(otelProvider)

	if promMetrics != nil {
		a.Add(promMetrics)
	}

	a.Add(svc.Adapters)
	a.Add(etcdServer)
	a.Add(frontendServer)

	if err := a.Run(ctx); err != nil {
		return fmt.Errorf("app run: %w", err)
	}

	return nil
}

// withDefaultServiceVersion falls back cfg.ServiceVersion to the ldflags-
// stamped build version when the operator hasn't set service.version /
// SERVICE_VERSION explicitly. cfg is a value, so the caller must use the
// returned copy.
func withDefaultServiceVersion(cfg config.Config) config.Config {
	if cfg.ServiceVersion == "" {
		cfg.ServiceVersion = version
	}

	return cfg
}

// bootstrap brings the storage format up to date, then performs idempotent
// superadmin seeding: the system:superadmin group, the (*,*,*) p-rule, and a
// type-specific admin identity. Safe to call on every startup — each step is
// idempotent.
//
//   - basic-auth: creates a local admin user from cfg.UI.Auth.BasicAuth and
//     adds it to the superadmin group.
//   - oidc: creates the group, policy, and a placeholder system user with
//     Email=cfg.UI.Auth.OIDC.AdminEmail. The first OIDC login matching that
//     email attaches its (provider, sub) identity to the placeholder and is
//     elevated into the group on callback.
//   - none: creates the synthetic passthrough user used by the interceptor.
func bootstrap(ctx context.Context, svc *service.Managers, cfg config.Config) error {
	// Storage format first: every later step, and every request, reads keys
	// through revision records. Idempotent.
	if err := upgradeRevisionRecords(ctx, svc); err != nil {
		return err
	}

	// Tokens created before Username existed get one derived from their old
	// name, so they can log in with `etcdctl --user`. Idempotent.
	assigned, err := svc.Services.Token.EnsureUsernames(ctx)
	if err != nil {
		return fmt.Errorf("backfill token usernames: %w", err)
	}

	if assigned > 0 {
		slog.InfoContext(ctx, "assigned usernames to existing tokens", "count", assigned)
	}

	if svc.Services.AdminBootstrap == nil {
		return nil
	}

	switch cfg.UI.Auth.Type {
	case domain.AuthTypeBasicAuth:
		err = svc.Services.AdminBootstrap.BootstrapBasic(
			ctx,
			cfg.UI.Auth.BasicAuth.Username,
			cfg.UI.Auth.BasicAuth.Password,
		)
	case domain.AuthTypeOIDC:
		err = svc.Services.AdminBootstrap.BootstrapOIDC(ctx, cfg.UI.Auth.OIDC.AdminEmail)
	case domain.AuthTypeNone:
		err = svc.Services.AdminBootstrap.BootstrapPassthrough(ctx)
	}

	if err != nil {
		return fmt.Errorf("admin bootstrap: %w", err)
	}

	return seedDemo(ctx, svc, cfg)
}

// upgradeRevisionRecords migrates a store written before revision records to
// them, and repairs them after a rollback to a release without them wrote to
// the store. Both are idempotent, and cheap when there is nothing to do.
func upgradeRevisionRecords(ctx context.Context, svc *service.Managers) error {
	migration, err := svc.Adapters.ConfigRepo.MigrateRevisionRecords(ctx)
	if err != nil {
		return fmt.Errorf("migrate revision records: %w", err)
	}

	if migration.Seeded > 0 {
		slog.InfoContext(ctx, "seeded revision records from current state", "keys", migration.Seeded)
	}

	unrecorded := migration.Unrecorded

	repair, err := svc.Adapters.ConfigRepo.ReconcileRevisionRecords(ctx)
	if err != nil {
		return fmt.Errorf("reconcile revision records: %w", err)
	}

	if repair.LegacyChanges > 0 {
		unrecorded = repair.Unrecorded

		slog.WarnContext(ctx, "repaired revision records after an older release wrote to the store; "+
			"history before the compacted revision is gone",
			"changes", repair.LegacyChanges,
			"reseeded", repair.Reseeded,
			"tombstoned", repair.Tombstoned,
			"compacted_revision", repair.Compacted,
		)
	}

	if unrecorded > 0 {
		slog.WarnContext(ctx, "some keys are too long to keep revision records: "+
			"reads at past revisions answer them from a snapshot, and puts to them are refused until they are deleted",
			"keys", unrecorded,
		)
	}

	return nil
}

// seedDemo populates sample data when DEMO_MODE is set. It is a no-op for a
// normal deployment. Idempotent for persistent data; simulated clients are
// re-injected on every startup because the monitor is in-memory.
func seedDemo(ctx context.Context, svc *service.Managers, cfg config.Config) error {
	if !cfg.Demo.Enabled {
		return nil
	}

	err := demo.Seed(ctx, demo.Deps{
		Namespaces: svc.Services.Namespace,
		Configs:    svc.Services.Config,
		Schemas:    svc.Services.Schema,
		Clients:    svc.Adapters.ClientRegistry,
	})
	if err != nil {
		return fmt.Errorf("seed demo data: %w", err)
	}

	return nil
}

// newFrontendServer builds the HTTP server of the Web UI, the ConnectRPC API,
// /metrics (when enabled) and the /livez and /readyz probes, which answer from
// a: readiness fails as soon as shutdown begins.
func newFrontendServer(
	a *coreapp.App,
	cfg config.Config,
	svc *service.Managers,
	promMetrics *service.PrometheusMetrics,
) (*corehttp.Server, error) {
	mux := http.NewServeMux()
	service.V2Routes(muxRoutes{mux: mux}, svc.V2Handlers, svc.Sessions, svc.Adapters.AuthUsers, cfg)

	if promMetrics != nil {
		mux.Handle(metricsPath, promMetrics.Handler())
	}

	// UI static file handler (serves frontend, fallback to index.html).
	if distFS := web.DistFS(); distFS != nil {
		mux.Handle("/", ui.NewHandler(distFS))
	}

	serverCfg := cfg.UI.Server
	// h2c: inside a cluster the hop to the pod is cleartext, and the Helm
	// chart advertises appProtocol: http2 — meshes and gateways then speak
	// HTTP/2 with prior knowledge. HTTP/1.1 stays on for probes.
	serverCfg.UnencryptedHTTP2 = true

	opts := append([]corehttp.Option{corehttp.WithName("frontend"), corehttp.WithProbes(a)}, httpTelemetry(cfg)...)

	server, err := corehttp.New(serverCfg, httpmiddleware.Recover(slog.Default())(mux), opts...)
	if err != nil {
		return nil, fmt.Errorf("create frontend server: %w", err)
	}

	return server, nil
}

// newEtcdServer builds the etcd-compatible gRPC server. The stats handler
// bridges connection and per-RPC events into the connected-clients monitor.
// The grpc.health.v1.Health service lets Envoy / k8s gRPC probes reach us on
// the same port as the etcd API; it answers from a, like the HTTP /readyz.
func newEtcdServer(a *coreapp.App, cfg config.Config, svc *service.Managers) (*coregrpc.Server, error) {
	statsHandler := grpctransport.NewStatsHandler(svc.Adapters.ClientRegistry)

	opts := slices.Concat(
		[]coregrpc.Option{
			coregrpc.WithName("etcd"),
			// Outermost, so a panic in the auth interceptors is recovered too.
			coregrpc.WithUnaryInterceptors(grpcmiddleware.RecoverUnary(slog.Default())),
			coregrpc.WithStreamInterceptors(grpcmiddleware.RecoverStream(slog.Default())),
			coregrpc.WithServerOptions(grpc.StatsHandler(statsHandler)),
			coregrpc.WithHealth(a),
		},
		grpcTelemetry(cfg),
		service.EtcdAuthOptions(svc.Services, svc.EtcdAuth),
	)

	server, err := coregrpc.New(cfg.Client.EtcdServer, opts...)
	if err != nil {
		return nil, fmt.Errorf("create etcd server: %w", err)
	}

	service.EtcdRoutes(server, svc.EtcdHandlers)

	return server, nil
}

// httpTelemetry keeps the frontend server's request spans and metrics off
// unless tracing is enabled. The server instruments with the otel globals by
// default, and with Prometheus on the global meter provider is the
// Prometheus one.
func httpTelemetry(cfg config.Config) []corehttp.Option {
	if cfg.Tracing.Enabled {
		return nil
	}

	return []corehttp.Option{
		corehttp.WithTracerProvider(tracenoop.NewTracerProvider()),
		corehttp.WithMeterProvider(metricnoop.NewMeterProvider()),
	}
}

// grpcTelemetry is httpTelemetry for the etcd gRPC server.
func grpcTelemetry(cfg config.Config) []coregrpc.Option {
	if cfg.Tracing.Enabled {
		return nil
	}

	return []coregrpc.Option{
		coregrpc.WithTracerProvider(tracenoop.NewTracerProvider()),
		coregrpc.WithMeterProvider(metricnoop.NewMeterProvider()),
	}
}

func setupLogger(cfg config.Config) {
	level := parseLogLevel(cfg.Log.Level)
	opts := &slog.HandlerOptions{AddSource: !cfg.Log.NoSource, Level: level}

	var handler slog.Handler
	if cfg.Log.Format == "text" {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}

	slog.SetDefault(slog.New(handler))
}

func parseLogLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// muxRoutes lets service.V2Routes mount its handlers on a ServeMux.
type muxRoutes struct {
	mux *http.ServeMux
}

func (r muxRoutes) Mount(pattern string, handler http.Handler) {
	r.mux.Handle(pattern, handler)
}
