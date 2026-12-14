package conformance_test

import (
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/server/v3/embed"
	"go.uber.org/zap"

	"github.com/sergeyslonimsky/elara/internal/domain"
	// Only for HashRawToken, to seed a token the way the token usecase stores
	// it; the handler integration tests do the same.
	"github.com/sergeyslonimsky/elara/internal/usecase/token" //nolint:depguard // test seeding, see above
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// confNamespace is the Elara namespace most scenario keys live under: Elara
// keys must name a namespace (/{ns}/{path}).
const confNamespace = "conf"

// progressNotifyInterval is the periodic progress interval of both servers.
// Production etcd uses 10 minutes; the suite shortens it so a ProgressNotify
// watch can be observed within a scenario.
const progressNotifyInterval = 300 * time.Millisecond

// maxRequestBytes lowers etcd's request (and watch fragment) limit from
// 1.5 MiB so the fragment scenario stays small.
const maxRequestBytes = 1 << 20

// grpcOverheadBytes is what etcd adds to maxRequestBytes to get the size at
// which it fragments a watch response; Elara is configured with the sum.
const grpcOverheadBytes = 512 << 10

// Credentials of the wildcard writer token the auth-enabled Elara variant
// logs in with (etcdctl-style --user/--password).
const (
	tokenUser   = "conformance-writer"
	tokenSecret = "elara_conformance-secret"
)

// server names a side of the comparison.
type server string

const (
	serverEtcd      server = "etcd"
	serverElara     server = "elara"
	serverElaraAuth server = "elara_auth"
	serverElaraPAT  server = "elara_pat"
)

// The user the PAT variant logs in as, and the group their rights come from.
const (
	patUser  = "conformance-pat@example.com"
	patGroup = "conformance-writers"
)

// startEtcd boots a single-member embedded etcd on loopback port-0 listeners
// in a temp dir and returns a client for its actual address.
func startEtcd(t *testing.T) *clientv3.Client {
	t.Helper()

	anyPort := url.URL{Scheme: "http", Host: "127.0.0.1:0"}

	cfg := embed.NewConfig()
	cfg.Name = "conformance"
	cfg.Dir = t.TempDir()
	cfg.UnsafeNoFsync = true
	// A non-default quota also sizes the backend mmap (quota + 10%) instead of
	// etcd's 10 GiB default. Dozens of 10 GiB mappings alive at once crash the
	// race detector's runtime on darwin/arm64.
	cfg.QuotaBackendBytes = 64 << 20
	cfg.MaxRequestBytes = maxRequestBytes
	cfg.WatchProgressNotifyInterval = progressNotifyInterval
	cfg.ZapLoggerBuilder = embed.NewZapLoggerBuilder(zap.NewNop())
	cfg.ListenClientUrls = []url.URL{anyPort}
	cfg.AdvertiseClientUrls = []url.URL{anyPort}
	cfg.ListenPeerUrls = []url.URL{anyPort}
	cfg.AdvertisePeerUrls = []url.URL{anyPort}
	cfg.InitialCluster = cfg.InitialClusterFromName(cfg.Name)

	e, err := embed.StartEtcd(cfg)
	require.NoError(t, err)
	t.Cleanup(e.Close)

	select {
	case <-e.Server.ReadyNotify():
	case <-time.After(syncTimeout):
		e.Server.Stop()
		t.Fatal("embedded etcd did not become ready")
	}

	require.NotEmpty(t, e.Clients)

	return newClient(t, clientv3.Config{Endpoints: []string{e.Clients[0].Addr().String()}})
}

// newElara boots Elara through the shared integration harness (fresh bbolt
// store, seed namespaces prod/staging/dev with two configs each) and
// pre-creates the "conf" namespace, so the first scenario write does not
// auto-vivify it. The lease expiry sweep runs as in production.
func newElara(t *testing.T) *itest.Suite {
	t.Helper()

	s := itest.New(t)
	s.Config.Watch.ProgressNotifyInterval = progressNotifyInterval
	s.Config.Watch.FragmentBytes = maxRequestBytes + grpcOverheadBytes
	require.NoError(t, s.Adapters.NamespaceRepo.Create(t.Context(), &domain.Namespace{Name: confNamespace}))
	s.StartLeaseExpirer(t)

	return s
}

// startElara serves the etcd port without the auth interceptor.
func startElara(t *testing.T) *clientv3.Client {
	t.Helper()

	harnessCli := newElara(t).StartEtcd(t)

	return newClient(t, clientv3.Config{Endpoints: harnessCli.Endpoints()})
}

// startElaraAuth serves the etcd port with the production auth interceptor
// and logs in with a wildcard writer token through Auth.Authenticate, so
// every request carries token metadata and passes the interceptor and its
// error rewriting.
func startElaraAuth(t *testing.T) *clientv3.Client {
	t.Helper()

	s := newElara(t)

	tok := &domain.Token{
		ID:         uuid.New().String(),
		IssuedBy:   "conformance@example.com",
		Name:       "conformance",
		Username:   tokenUser,
		TokenHash:  token.HashRawToken(tokenSecret),
		Namespaces: []string{"*"},
		Role:       domain.RoleWriter,
		CreatedAt:  time.Now().UTC(),
	}
	require.NoError(t, tok.Validate())
	require.NoError(t, s.Adapters.AuthTokens.Create(t.Context(), tok))

	addr := s.StartEtcdWithAuth(t)

	return newClient(t, clientv3.Config{Endpoints: []string{addr}, Username: tokenUser, Password: tokenSecret})
}

// startElaraPAT serves the etcd port with the production auth interceptor and
// logs in as a user (etcdctl-style --user=<email> --password=elp_…) with an
// unscoped personal access token. The user's group reads and writes every
// namespace, so the PAT may do what the wildcard writer token of
// startElaraAuth does — through the owner's Casbin rights instead of a grant
// of its own.
func startElaraPAT(t *testing.T) *clientv3.Client {
	t.Helper()

	s := newElara(t)
	s.AddPersona(t, patUser, patGroup, itest.NamespacePerms(
		patGroup,
		[]domain.Action{domain.ActionRead, domain.ActionWrite},
		domain.DomainAll,
	))
	pat := s.IssuePAT(t, patUser, domain.PATScope{})

	addr := s.StartEtcdWithAuth(t)

	return newClient(t, clientv3.Config{Endpoints: []string{addr}, Username: patUser, Password: pat.Secret})
}

func newClient(t *testing.T, cfg clientv3.Config) *clientv3.Client {
	t.Helper()

	cfg.DialTimeout = 5 * time.Second
	cfg.Logger = zap.NewNop()

	cli, err := clientv3.New(cfg)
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
