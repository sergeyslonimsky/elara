//go:build integration

// Namespace registration by etcd writes (ADR 0005), through clientv3 against
// the real etcd-compatible gRPC server, real bbolt storage and the namespace
// listing usecase the UI reads. A Put under a new first key segment registers
// it as a namespace when the domain and storage accept the name; a prefix they
// refuse is still stored and served as plain etcd keys, and never breaks the
// listing.
package etcdv3_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	nsuc "github.com/sergeyslonimsky/elara/internal/usecase/namespace"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// listNamespaceNames lists every namespace as the superadmin persona sees it
// in the UI.
func listNamespaceNames(t *testing.T, s *itest.Suite) []string {
	t.Helper()

	admin, err := s.Adapters.AuthUsers.GetByEmail(t.Context(), itest.DefaultPersonas["admin"].Email)
	require.NoError(t, err)

	ctx := authctx.WithSession(t.Context(), &domain.Session{UserID: admin.ID.String()}, admin)

	var params nsuc.ListParams
	params.Limit = 1000

	page, err := s.Services.Namespace.List(ctx, params)
	require.NoError(t, err)

	names := make([]string, 0, len(page.Items))
	for _, ns := range page.Items {
		names = append(names, ns.Name)
	}

	return names
}

func TestIntegration_KV_PutRegistersNamespace(t *testing.T) {
	t.Parallel()

	// tooLong is one byte over the namespace repository's 16 KiB name cap.
	tooLong := strings.Repeat("n", 16*1024+1)

	tests := []struct {
		name string
		// write puts each of keys and returns the first error.
		write func(ctx context.Context, cli *clientv3.Client, keys []string) error
		keys  []string
		// registered are the namespaces the writes must add to the listing;
		// nil means the listing must not change at all.
		registered []string
	}{
		{
			name:       "mixed case prefix is registered as is",
			write:      putEach,
			keys:       []string{"/MyApp/k"},
			registered: []string{"MyApp"},
		},
		{
			name:       "prefixes differing only in case are two namespaces",
			write:      putEach,
			keys:       []string{"/MyApp/k", "/myapp/k"},
			registered: []string{"MyApp", "myapp"},
		},
		{
			name:       "txn put registers the prefix",
			write:      txnPutAll,
			keys:       []string{"/my.service/k", "/a b/k"},
			registered: []string{"my.service", "a b"},
		},
		{
			name:  "invalid UTF-8 prefix is stored but not registered",
			write: putEach,
			keys:  []string{"/\xff\xfe/k"},
		},
		{
			name:  "invalid UTF-8 prefix in a txn is stored but not registered",
			write: txnPutAll,
			keys:  []string{"/\xff\xfe/k"},
		},
		{
			name:  "star prefix is stored but not registered",
			write: putEach,
			keys:  []string{"/*/k"},
		},
		{
			name:  "parent directory prefix is stored but not registered",
			write: putEach,
			keys:  []string{"/../k"},
		},
		{
			name:  "dot prefix is stored but not registered",
			write: putEach,
			keys:  []string{"/./k"},
		},
		{
			name:  "prefix over the storage name cap is stored but not registered",
			write: putEach,
			keys:  []string{"/" + tooLong + "/k"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			cli := s.StartEtcd(t)

			before := listNamespaceNames(t, s)
			for _, ns := range tt.registered {
				require.NotContains(t, before, ns, "precondition: namespace not seeded")
			}

			require.NoError(t, tt.write(t.Context(), cli, tt.keys))

			for _, key := range tt.keys {
				get, err := cli.Get(t.Context(), key)
				require.NoError(t, err)
				require.Lenf(t, get.Kvs, 1, "key %q must be readable over etcd", key)
				assert.Equal(t, key, string(get.Kvs[0].GetKey()))
				assert.Equal(t, "v", string(get.Kvs[0].GetValue()))
			}

			after := listNamespaceNames(t, s)
			assert.ElementsMatch(t, append(before, tt.registered...), after)
		})
	}
}

func putEach(ctx context.Context, cli *clientv3.Client, keys []string) error {
	for _, key := range keys {
		if _, err := cli.Put(ctx, key, "v"); err != nil {
			return err
		}
	}

	return nil
}

func txnPutAll(ctx context.Context, cli *clientv3.Client, keys []string) error {
	ops := make([]clientv3.Op, 0, len(keys))
	for _, key := range keys {
		ops = append(ops, clientv3.OpPut(key, "v"))
	}

	_, err := cli.Txn(ctx).Then(ops...).Commit()

	return err
}
