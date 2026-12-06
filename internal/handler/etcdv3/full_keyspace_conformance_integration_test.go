//go:build integration

// Full-keyspace conformance against a real clientv3. `etcdctl get / --prefix`,
// `get "" --prefix` and `get --from-key ""` send start keys ("/", "\x00") and
// range ends ("0", "\x00") that lie outside the "/{ns}/{path}" encoding. They
// must decode to a full scan, which only an unrestricted ("*") token may run.
package etcdv3_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/token"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// fullKeyspaceSeed is every key the integration suite seeds: /api.json and
// /db.json in each of the dev, prod and staging namespaces.
var fullKeyspaceSeed = []string{
	"/dev/api.json", "/dev/db.json",
	"/prod/api.json", "/prod/db.json",
	"/staging/api.json", "/staging/db.json",
}

type keyspacePrincipal int

const (
	wildcardReader keyspacePrincipal = iota
	wildcardWriter
	scopedWriter
)

// newKeyspaceClient stores a token for principal and returns a client that
// authenticates with it. Each principal gets its own username and secret, so a
// test can hold several clients on one server.
func newKeyspaceClient(t *testing.T, s *itest.Suite, addr string, principal keyspacePrincipal) *clientv3.Client {
	t.Helper()

	var (
		username, raw string
		namespaces    []string
		role          domain.Role
	)

	switch principal {
	case wildcardReader:
		username, raw, namespaces, role = "ci-wildreader", "elara_wildcard-reader", []string{"*"}, domain.RoleReader
	case wildcardWriter:
		username, raw, namespaces, role = "ci-wildwriter", "elara_wildcard-writer", []string{"*"}, domain.RoleWriter
	case scopedWriter:
		username, raw, namespaces, role = "ci-prodwriter", "elara_prod-writer", []string{"prod"}, domain.RoleWriter
	}

	tok := &domain.Token{
		ID:         uuid.New().String(),
		IssuedBy:   "alice@example.com",
		Name:       "ci",
		Username:   username,
		TokenHash:  token.HashRawToken(raw),
		Namespaces: namespaces,
		Role:       role,
		CreatedAt:  time.Now().UTC(),
	}
	require.NoError(t, tok.Validate())
	require.NoError(t, s.Adapters.AuthTokens.Create(t.Context(), tok))

	cli, err := newAuthClient(t, clientv3.Config{Endpoints: []string{addr}, Token: raw})
	require.NoError(t, err)

	return cli
}

// startSeededKeyspace boots an auth-enabled etcd server over a suite holding
// fullKeyspaceSeed and returns the suite, the server address and a wildcard
// writer client.
func startSeededKeyspace(t *testing.T) (*itest.Suite, string, *clientv3.Client) {
	t.Helper()

	s := itest.New(t)
	addr := s.StartEtcdWithAuth(t)
	seeder := newKeyspaceClient(t, s, addr, wildcardWriter)

	return s, addr, seeder
}

func kvKeys(kvs []*mvccpb.KeyValue) []string {
	keys := make([]string, 0, len(kvs))
	for _, kv := range kvs {
		keys = append(keys, string(kv.GetKey()))
	}

	sort.Strings(keys)

	return keys
}

func TestIntegration_FullKeyspace_Get(t *testing.T) {
	t.Parallel()

	shapes := []struct {
		name string
		key  string
		opts []clientv3.OpOption
	}{
		{name: "slash prefix", key: "/", opts: []clientv3.OpOption{clientv3.WithPrefix()}},
		{name: "empty prefix", key: "", opts: []clientv3.OpOption{clientv3.WithPrefix()}},
		{name: "empty from-key", key: "", opts: []clientv3.OpOption{clientv3.WithFromKey()}},
	}

	principals := []struct {
		name      string
		principal keyspacePrincipal
		errIs     error
	}{
		{name: "wildcard reader", principal: wildcardReader},
		{name: "scoped token", principal: scopedWriter, errIs: rpctypes.ErrPermissionDenied},
	}

	for _, shape := range shapes {
		for _, p := range principals {
			t.Run(shape.name+"/"+p.name, func(t *testing.T) {
				t.Parallel()

				s, addr, _ := startSeededKeyspace(t)
				cli := newKeyspaceClient(t, s, addr, p.principal)

				resp, err := cli.Get(t.Context(), shape.key, shape.opts...)

				if p.errIs != nil {
					require.ErrorIs(t, err, p.errIs)

					return
				}

				require.NoError(t, err)
				assert.Equal(t, fullKeyspaceSeed, kvKeys(resp.Kvs))
				assert.Equal(t, int64(len(fullKeyspaceSeed)), resp.Count)
			})
		}
	}
}

func TestIntegration_FullKeyspace_Delete(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		principal     keyspacePrincipal
		errIs         error
		wantDeleted   int64
		wantRemaining []string
	}{
		{
			name:          "wildcard reader denied",
			principal:     wildcardReader,
			errIs:         rpctypes.ErrPermissionDenied,
			wantRemaining: fullKeyspaceSeed,
		},
		{
			name:          "scoped writer denied",
			principal:     scopedWriter,
			errIs:         rpctypes.ErrPermissionDenied,
			wantRemaining: fullKeyspaceSeed,
		},
		{
			name:          "wildcard writer deletes every namespace",
			principal:     wildcardWriter,
			wantDeleted:   int64(len(fullKeyspaceSeed)),
			wantRemaining: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, addr, seeder := startSeededKeyspace(t)

			cli := seeder
			if tt.principal != wildcardWriter {
				cli = newKeyspaceClient(t, s, addr, tt.principal)
			}

			resp, err := cli.Delete(t.Context(), "", clientv3.WithPrefix())

			remaining, rerr := seeder.Get(t.Context(), "", clientv3.WithPrefix())
			require.NoError(t, rerr)
			assert.Equal(t, tt.wantRemaining, kvKeys(remaining.Kvs))

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantDeleted, resp.Deleted)
		})
	}
}

func TestIntegration_FullKeyspace_Txn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		principal keyspacePrincipal
		errIs     error
	}{
		{name: "wildcard reader", principal: wildcardReader},
		{name: "scoped token denied", principal: scopedWriter, errIs: rpctypes.ErrPermissionDenied},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, addr, _ := startSeededKeyspace(t)
			cli := newKeyspaceClient(t, s, addr, tt.principal)

			resp, err := cli.Txn(t.Context()).Then(clientv3.OpGet("", clientv3.WithPrefix())).Commit()

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
			require.True(t, resp.Succeeded)
			require.Len(t, resp.Responses, 1)
			assert.Equal(t, fullKeyspaceSeed, kvKeys(resp.Responses[0].GetResponseRange().GetKvs()))
		})
	}
}

func TestIntegration_FullKeyspace_Watch_Wildcard(t *testing.T) {
	t.Parallel()

	_, _, cli := startSeededKeyspace(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)

	wch := cli.Watch(ctx, "", clientv3.WithPrefix(), clientv3.WithCreatedNotify())

	created, ok := <-wch
	require.True(t, ok, "watch channel closed before its created notification")
	require.True(t, created.Created)
	require.NoError(t, created.Err())

	want := []string{"/prod/new.json", "/staging/new.json"}
	for _, k := range want {
		_, err := cli.Put(ctx, k, `{"v":2}`)
		require.NoError(t, err)
	}

	var got []string

	for len(got) < len(want) {
		select {
		case resp, ok := <-wch:
			require.True(t, ok, "watch closed before delivering every put")
			require.NoError(t, resp.Err())

			for _, ev := range resp.Events {
				got = append(got, string(ev.GetKv().GetKey()))
			}
		case <-ctx.Done():
			t.Fatalf("watch delivered %v, want %v", got, want)
		}
	}

	assert.Equal(t, want, got)
}

func TestIntegration_FullKeyspace_Watch_ScopedDenied(t *testing.T) {
	t.Parallel()

	s, addr, _ := startSeededKeyspace(t)
	cli := newKeyspaceClient(t, s, addr, scopedWriter)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)

	wch := cli.Watch(ctx, "", clientv3.WithPrefix())

	resp, ok := <-wch
	require.True(t, ok, "denied watch must deliver its error before closing")
	assert.True(t, resp.Canceled)
	require.ErrorIs(t, resp.Err(), rpctypes.ErrPermissionDenied)

	_, ok = <-wch
	assert.False(t, ok, "denied watch channel must close after the error")
}
