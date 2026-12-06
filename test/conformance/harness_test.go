package conformance_test

import (
	"net"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/server/v3/embed"
	"go.uber.org/zap"

	"github.com/sergeyslonimsky/elara/internal/domain"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// confNamespace is the Elara namespace every scenario key lives under: Elara
// keys must name a namespace (/{ns}/{path}), so all scenario keys start with
// "/conf/".
const confNamespace = "conf"

// progressNotifyInterval is the embedded etcd's periodic progress interval.
// Production etcd uses 10 minutes; the suite shortens it so a ProgressNotify
// watch can be observed within a scenario.
const progressNotifyInterval = 300 * time.Millisecond

const startTimeout = 30 * time.Second

// server names the side of the comparison.
type server string

const (
	serverEtcd  server = "etcd"
	serverElara server = "elara"
)

// startEtcd boots a single-member embedded etcd on loopback ports in a temp
// dir and returns a connected client.
func startEtcd(t *testing.T) *clientv3.Client {
	t.Helper()

	cfg := embed.NewConfig()
	cfg.Name = "conformance"
	cfg.Dir = t.TempDir()
	cfg.UnsafeNoFsync = true
	// A non-default quota also sizes the backend mmap (quota + 10%) instead of
	// etcd's 10 GiB default. Dozens of 10 GiB mappings alive at once crash the
	// race detector's runtime on darwin/arm64.
	cfg.QuotaBackendBytes = 64 << 20
	cfg.WatchProgressNotifyInterval = progressNotifyInterval
	cfg.ZapLoggerBuilder = embed.NewZapLoggerBuilder(zap.NewNop())

	clientURL := loopbackURL(t)
	peerURL := loopbackURL(t)

	cfg.ListenClientUrls = []url.URL{clientURL}
	cfg.AdvertiseClientUrls = []url.URL{clientURL}
	cfg.ListenPeerUrls = []url.URL{peerURL}
	cfg.AdvertisePeerUrls = []url.URL{peerURL}
	cfg.InitialCluster = cfg.InitialClusterFromName(cfg.Name)

	e, err := embed.StartEtcd(cfg)
	require.NoError(t, err)
	t.Cleanup(e.Close)

	select {
	case <-e.Server.ReadyNotify():
	case <-time.After(startTimeout):
		e.Server.Stop()
		t.Fatal("embedded etcd did not become ready")
	}

	return newClient(t, clientURL.Host)
}

// startElara boots Elara through the shared integration harness (fresh bbolt
// store, seed namespaces prod/staging/dev with two configs each, etcd port
// without the auth interceptor) and pre-creates the "conf" namespace, so the
// first scenario write does not auto-vivify it.
func startElara(t *testing.T) *clientv3.Client {
	t.Helper()

	s := itest.New(t)
	require.NoError(t, s.Adapters.NamespaceRepo.Create(t.Context(), &domain.Namespace{Name: confNamespace}))
	s.StartLeaseExpirer(t)

	// The harness hands back its own client; the suite builds one with the
	// same settings as the etcd side so both behave identically.
	harnessCli := s.StartEtcd(t)

	return newClient(t, harnessCli.Endpoints()[0])
}

func newClient(t *testing.T, endpoint string) *clientv3.Client {
	t.Helper()

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{endpoint},
		DialTimeout: 5 * time.Second,
		Logger:      zap.NewNop(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = cli.Close() })

	return cli
}

// mirrorFixture copies every key Elara holds before the scenario starts (its
// seed configs) into etcd, so full-keyspace and from-key ranges see the same
// data on both sides. Values are copied byte for byte.
func mirrorFixture(t *testing.T, from, to *clientv3.Client) {
	t.Helper()

	resp, err := from.Get(t.Context(), "\x00", clientv3.WithFromKey())
	require.NoError(t, err)

	for _, kv := range resp.Kvs {
		_, err := to.Put(t.Context(), string(kv.GetKey()), string(kv.GetValue()))
		require.NoError(t, err)
	}
}

// loopbackURL reserves a free loopback port. The listener is closed before
// etcd binds it; the window is tiny and only matters for the peer URL, which
// etcd needs to know before it starts listening.
func loopbackURL(t *testing.T) url.URL {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	addr, ok := l.Addr().(*net.TCPAddr)
	require.True(t, ok, "tcp listener address")
	require.NoError(t, l.Close())

	return url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(addr.Port))}
}
