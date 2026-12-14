package integration

import (
	"context"
	"net"
	"testing"
	"time"

	coregrpc "github.com/eidon-go/core/contrib/grpc"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/di/service"
	"github.com/sergeyslonimsky/elara/internal/domain"
)

// etcdShutdownTimeout bounds the drain of a test's etcd server at cleanup.
const etcdShutdownTimeout = 5 * time.Second

// StartEtcd boots a real etcd-compatible gRPC server (KV/Watch/Maintenance/
// Cluster/Lease) backed by s's adapters — the same bbolt store already wired
// for the HTTP suite — on an ephemeral port, and returns a connected
// clientv3.Client.
//
// No auth interceptor is installed: this exercises unauthenticated
// wire-protocol behavior only.
//
// Leases are served but do not expire here: the sweep is a separate worker, so
// a test that waits for a TTL to run out must also call StartLeaseExpirer.
func (s *Suite) StartEtcd(t *testing.T) *clientv3.Client {
	t.Helper()

	cfg := s.Config
	cfg.Client.Auth.Enabled = false

	addr := s.startEtcdWithConfig(t, cfg)

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{addr},
		DialTimeout: 5 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	return cli
}

// StartEtcdWithAuth boots the same server with client auth enabled — the
// token interceptor installed and Auth.Authenticate live — and returns its
// address, so the test builds clients with whatever credentials it checks.
func (s *Suite) StartEtcdWithAuth(t *testing.T) string {
	t.Helper()

	cfg := s.Config
	cfg.Client.Auth.Enabled = true

	return s.startEtcdWithConfig(t, cfg)
}

// StartEtcdWithStreamRecheck is StartEtcdWithAuth with open streams
// re-authenticating their credential every interval, so a test of a credential
// revoked mid-stream waits a fraction of the production interval.
func (s *Suite) StartEtcdWithStreamRecheck(t *testing.T, interval time.Duration) string {
	t.Helper()

	cfg := s.Config
	cfg.Client.Auth.Enabled = true
	cfg.Client.Auth.StreamRecheckInterval = interval

	return s.startEtcdWithConfig(t, cfg)
}

// StartEtcdWithUIAuth is StartEtcdWithAuth with the UI auth settings replaced
// by enabled and authType, which decide whether the port admits PATs. Only
// the port follows them: the suite's services stay as New built them, so a
// test can issue a PAT and then boot a port that must refuse it.
func (s *Suite) StartEtcdWithUIAuth(t *testing.T, enabled bool, authType domain.AuthType) string {
	t.Helper()

	cfg := s.Config
	cfg.Client.Auth.Enabled = true
	cfg.UI.Auth.Enabled = enabled
	cfg.UI.Auth.Type = authType

	return s.startEtcdWithConfig(t, cfg)
}

// startEtcdWithConfig boots the server with the etcd-port admission that cfg
// derives in production (service.EtcdSettingsFromConfig) and returns its address.
// Unless cfg names advertise URLs, the port advertises the address it actually
// listens on, as a production server advertises how clients reach it.
func (s *Suite) startEtcdWithConfig(t *testing.T, cfg config.Config) string {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	if len(cfg.Client.EtcdAdvertiseURLs) == 0 {
		cfg.Client.EtcdAdvertiseURLs = []string{"http://" + listener.Addr().String()}
	}

	settings := service.EtcdSettingsFromConfig(cfg)
	auth := settings.Auth
	handlers := service.NewEtcdHandlers(s.Adapters, s.Services, settings)

	opts := append(
		[]coregrpc.Option{coregrpc.WithListener(listener)},
		service.EtcdAuthOptions(s.Services, auth)...,
	)

	grpcServer, err := coregrpc.New(coregrpc.Config{}, opts...)
	require.NoError(t, err)
	service.EtcdRoutes(grpcServer, handlers)
	require.NoError(t, grpcServer.Start(ctx))

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = grpcServer.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()

		// Cancelling Run's ctx starts the drain; Shutdown bounds it.
		shutdownCtx, cancelShutdown := context.WithTimeout(context.WithoutCancel(ctx), etcdShutdownTimeout)
		defer cancelShutdown()

		_ = grpcServer.Shutdown(shutdownCtx)
		<-done
	})

	return listener.Addr().String()
}

// StartLeaseExpirer runs the lease expiry sweep for the duration of the test.
//
// In production this is a goroutine started at boot (cmd/service/main.go). Tests
// opt in because most of them have no expiring lease, and a sweep ticking under
// every suite would be work no assertion depends on.
//
// Its pace comes from the suite's config (testConfig sets a short interval, so a
// test waiting for an expiry waits a fraction of a second rather than the
// production second).
func (s *Suite) StartLeaseExpirer(t *testing.T) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	expirer := s.Services.LeaseExpirer

	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = expirer.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// StartHistoryPruner runs the history retention worker for the duration of the
// test, as cmd/service/main.go does at boot. It prunes only when the suite's
// config sets History.RetainRevisions; NewWithConfig lets a test set it, and
// testConfig paces the worker far faster than production.
func (s *Suite) StartHistoryPruner(t *testing.T) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	pruner := s.Services.HistoryPruner

	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = pruner.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
	})
}
