package service

import (
	"time"

	coregrpc "github.com/eidon-go/core/contrib/grpc"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"google.golang.org/grpc"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	etcdinterceptor "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/interceptor"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/patscope"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
	grpctransport "github.com/sergeyslonimsky/elara/internal/transport/grpc"
)

// EtcdAuth is how the etcd port admits callers.
type EtcdAuth struct {
	// Enabled mirrors client.auth.enabled: credentials are checked.
	Enabled bool
	// SkipPermissions admits a request without a usable credential as the
	// bypass principal (dangerously.skip.permissions).
	SkipPermissions bool
	// PATs admits users' personal access tokens next to service tokens.
	PATs bool
	// StreamRecheckInterval is how often an open stream authenticates its
	// credential again (client.auth.stream_recheck_interval).
	StreamRecheckInterval time.Duration
}

// EtcdAuthFromConfig derives EtcdAuth from the configuration. Personal access
// tokens are admitted exactly when users can issue them (patsEnabled).
func EtcdAuthFromConfig(cfg config.Config) EtcdAuth {
	return EtcdAuth{
		Enabled:               cfg.Client.Auth.Enabled,
		SkipPermissions:       cfg.DangerouslySkipPermissions,
		PATs:                  patsEnabled(cfg),
		StreamRecheckInterval: cfg.Client.Auth.StreamRecheckInterval,
	}
}

// EtcdSettings is what the etcd port's handlers take from configuration, in
// one place, so a new setting is a field here rather than another parameter
// threaded through every caller.
type EtcdSettings struct {
	Auth EtcdAuth
	// ClientURLs are the URLs the port advertises for itself
	// (client.etcd.advertise_urls).
	ClientURLs []string
	// Watch paces the Watch API (progress notifications).
	Watch config.Watch
}

// EtcdSettingsFromConfig derives EtcdSettings from the configuration.
func EtcdSettingsFromConfig(cfg config.Config) EtcdSettings {
	return EtcdSettings{
		Auth:       EtcdAuthFromConfig(cfg),
		ClientURLs: cfg.Client.EtcdAdvertiseURLs,
		Watch:      cfg.Watch,
	}
}

type EtcdHandlers struct {
	Auth        *etcdv3.AuthServer
	KV          *etcdv3.KVServer
	Watch       *etcdv3.WatchServer
	Maintenance *etcdv3.MaintenanceServer
	Cluster     *etcdv3.ClusterServer
	Lease       *etcdv3.LeaseServer
}

// NewEtcdHandlers wires the etcd-compatible gRPC API. KV goes through
// services.Config (usecase/config); Watch/Maintenance/Cluster still talk to
// the repo directly.
//
// With auth.Enabled off, Auth.Authenticate answers "auth not enabled" so
// credential-configured clients still connect.
//
// With auth.PATs off no PAT rule set is registered, so a PAT principal is
// refused at authorization as well as at admission. With it on, a PAT is
// judged against services.PATPermissions, a PDP that never skips checks.
// Config validation already keeps skip-permissions away from every
// configuration that admits PATs; this does not depend on that.
func NewEtcdHandlers(adapters *Adapters, services *Services, settings EtcdSettings) *EtcdHandlers {
	auth := settings.Auth

	authz := etcdauthz.New(tokenscope.New(), nil)
	if auth.PATs {
		authz = etcdauthz.New(tokenscope.New(), patscope.New(services.PATPermissions))
	}

	authOpts := []etcdv3.AuthServerOption{etcdv3.WithAuthView(services.EtcdAuth)}
	if auth.PATs {
		authOpts = append(authOpts, etcdv3.WithPATLogin(services.PAT))
	}

	// WatchServer integrates with the connected-clients monitor: each create/cancel
	// adjusts the active-watches counter on the originating connection. The conn
	// ID is stashed by the gRPC stats.Handler at TagConn time.
	watchServer := etcdv3.NewWatchServer(adapters.ConfigRepo, adapters.Watch, authz).
		WithTracker(adapters.ClientRegistry, grpctransport.ConnIDFromContext).
		WithProgressNotifyInterval(settings.Watch.ProgressNotifyInterval).
		WithFragmentBytes(settings.Watch.FragmentBytes)

	return &EtcdHandlers{
		Auth:  etcdv3.NewAuthServer(services.Token, adapters.ConfigRepo, authz, auth.Enabled, authOpts...),
		KV:    etcdv3.NewKVServer(services.Config, authz),
		Watch: watchServer,
		Maintenance: etcdv3.NewMaintenanceServer(
			adapters.ConfigRepo,
			services.Config,
			adapters.StorageStats,
			adapters.StorageSnapshots,
			authz,
		),
		Cluster: etcdv3.NewClusterServer(adapters.ConfigRepo, authz, settings.ClientURLs),
		Lease:   etcdv3.NewLeaseServer(services.Lease, adapters.ConfigRepo, authz),
	}
}

// EtcdAuthOptions returns the gRPC server options that put a principal on
// every etcd request. With authentication on (or permissions skipped) that is
// the token interceptor; with skipPermissions it admits a request without a
// usable token as the bypass principal instead of rejecting it. With
// authentication off every request is the auth-disabled principal. Either way
// a handler never sees a request without one.
func EtcdAuthOptions(services *Services, auth EtcdAuth) []coregrpc.Option {
	if !auth.Enabled && !auth.SkipPermissions {
		ai := etcdinterceptor.NewAuthDisabledInterceptor()

		return []coregrpc.Option{
			coregrpc.WithUnaryInterceptors(ai.Unary()),
			coregrpc.WithStreamInterceptors(ai.Stream()),
		}
	}

	opts := []etcdinterceptor.TokenInterceptorOption{
		etcdinterceptor.WithTokenSkipPermissions(auth.SkipPermissions),
		etcdinterceptor.WithStreamRecheckInterval(auth.StreamRecheckInterval),
	}
	if auth.PATs {
		opts = append(opts, etcdinterceptor.WithPATs(services.PAT))
	}

	ti := etcdinterceptor.NewTokenInterceptor(services.Token, opts...)

	return []coregrpc.Option{
		coregrpc.WithUnaryInterceptors(ti.Unary()),
		coregrpc.WithStreamInterceptors(ti.Stream()),
	}
}

// EtcdRoutes registers all etcd v3 gRPC services on the given gRPC server.
func EtcdRoutes(server grpc.ServiceRegistrar, handlers *EtcdHandlers) {
	etcdserverpb.RegisterAuthServer(server, handlers.Auth)
	etcdserverpb.RegisterKVServer(server, handlers.KV)
	etcdserverpb.RegisterWatchServer(server, handlers.Watch)
	etcdserverpb.RegisterMaintenanceServer(server, handlers.Maintenance)
	etcdserverpb.RegisterClusterServer(server, handlers.Cluster)
	etcdserverpb.RegisterLeaseServer(server, handlers.Lease)
}
