package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
)

// Sibling namespaces whose storage order (namespace + 0x00 + path) differs
// from etcd order ("/{namespace}{path}"): in etcd "/a-x/…" < "/a/…" < "/ab/…"
// and "/ns-x/…" < "/ns/…" < "/ns0/…", because '-' sorts below '/'.
var siblingNamespaces = []string{"ns", "ns-x", "ns0", "a", "a-x", "ab"}

func seedSiblings(t *testing.T) *configrepo.Repository {
	t.Helper()

	repo, nsr, _ := newRepo(t)

	for _, ns := range siblingNamespaces {
		seedNamespace(t, nsr, ns)

		for _, path := range []string{"/k", "/z"} {
			_, _, err := repo.PutKey(t.Context(), ns, path, []byte("v"), domain.LeaseAssignment{})
			require.NoError(t, err)
		}
	}

	_, _, err := repo.PutKey(t.Context(), "ns", "/a", []byte("v"), domain.LeaseAssignment{})
	require.NoError(t, err)

	return repo
}

func etcdKeys(kvs []*domain.KVPair) []string {
	keys := make([]string, 0, len(kvs))
	for _, kv := range kvs {
		keys = append(keys, string(domain.EncodeKey(domain.KeyRef{Namespace: kv.Namespace, Path: kv.Path})))
	}

	return keys
}

func TestRepository_RangeQuery_EtcdOrderAcrossNamespaces(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		keys     domain.KeyRange
		limit    int64
		want     []string
		wantMore bool
	}{
		{
			name: "full keyspace in etcd order",
			keys: domaintest.FullKeyRange(),
			want: []string{
				"/a-x/k", "/a-x/z", "/a/k", "/a/z", "/ab/k", "/ab/z",
				"/ns-x/k", "/ns-x/z", "/ns/a", "/ns/k", "/ns/z", "/ns0/k", "/ns0/z",
			},
		},
		{
			name: "bare namespace start takes the dashed sibling too",
			keys: domaintest.KeyRange([]byte("/ns"), []byte("/ns/z")),
			want: []string{"/ns-x/k", "/ns-x/z", "/ns/a", "/ns/k"},
		},
		{
			name: "from a namespace on leaves out siblings that sort before it",
			keys: domaintest.KeyRange([]byte("/ns/"), nil),
			want: []string{"/ns/a", "/ns/k", "/ns/z", "/ns0/k", "/ns0/z"},
		},
		{
			name: "namespace prefix range holds that namespace only",
			keys: domaintest.NamespaceKeyRange("ns"),
			want: []string{"/ns/a", "/ns/k", "/ns/z"},
		},
		{
			name: "bounded range ending at a bare namespace",
			keys: domaintest.KeyRange([]byte("/a"), []byte("/ab")),
			want: []string{"/a-x/k", "/a-x/z", "/a/k", "/a/z"},
		},
		{
			name:     "limit takes the first keys in etcd order",
			keys:     domaintest.FullKeyRange(),
			limit:    3,
			want:     []string{"/a-x/k", "/a-x/z", "/a/k"},
			wantMore: true,
		},
		{
			name:  "limit equal to the match count reports no more",
			keys:  domaintest.NamespaceKeyRange("ns"),
			limit: 3,
			want:  []string{"/ns/a", "/ns/k", "/ns/z"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := seedSiblings(t)

			got, more, err := repo.RangeQuery(t.Context(), tt.keys, tt.limit, 0, true)
			require.NoError(t, err)
			assert.Equal(t, tt.want, etcdKeys(got))
			assert.Equal(t, tt.wantMore, more)
		})
	}
}

func TestRepository_CountRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		keys domain.KeyRange
		// atBefore counts at the revision before the later writes.
		atBefore bool
		want     int64
	}{
		{
			name: "full keyspace",
			keys: domaintest.FullKeyRange(),
			want: 13,
		},
		{
			name: "bare namespace start counts the dashed sibling too",
			keys: domaintest.KeyRange([]byte("/ns"), []byte("/ns/z")),
			want: 4,
		},
		{
			name: "namespace prefix range",
			keys: domaintest.NamespaceKeyRange("ns"),
			want: 3,
		},
		{
			name: "single missing key",
			keys: domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/none"}),
			want: 0,
		},
		{
			name:     "at a revision leaves out keys created since and keeps keys deleted since",
			keys:     domaintest.NamespaceKeyRange("ns"),
			atBefore: true,
			want:     3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := seedSiblings(t)
			ctx := t.Context()

			before, err := repo.CurrentRevisionValue(ctx)
			require.NoError(t, err)

			_, _, err = repo.PutKey(ctx, "ns", "/later", []byte("new"), domain.LeaseAssignment{})
			require.NoError(t, err)

			_, _, err = repo.DeleteRangeKeys(
				ctx, domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/a"}), false,
			)
			require.NoError(t, err)

			var revision int64
			if tt.atBefore {
				revision = before
			}

			got, err := repo.CountRange(ctx, tt.keys, revision)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)

			all, _, err := repo.RangeQuery(ctx, tt.keys, 0, revision, true)
			require.NoError(t, err)
			assert.Len(t, all, int(tt.want), "the count is what an unlimited range returns")
		})
	}
}

func TestRepository_CountRange_InvalidRange(t *testing.T) {
	t.Parallel()

	repo := seedSiblings(t)

	_, err := repo.CountRange(t.Context(), domain.KeyRange{}, 0)
	require.ErrorIs(t, err, domain.ErrInvalidKeyRange)
}

func TestRepository_DeleteRangeKeys_ExactlyTheEtcdRange(t *testing.T) {
	t.Parallel()

	repo := seedSiblings(t)
	ctx := t.Context()

	deleted, _, err := repo.DeleteRangeKeys(ctx, domaintest.KeyRange([]byte("/ns"), []byte("/ns/z")), true)
	require.NoError(t, err)
	assert.Equal(t, []string{"/ns-x/k", "/ns-x/z", "/ns/a", "/ns/k"}, etcdKeys(deleted))

	remaining, _, err := repo.RangeQuery(ctx, domaintest.FullKeyRange(), 0, 0, true)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"/a-x/k", "/a-x/z", "/a/k", "/a/z", "/ab/k", "/ab/z", "/ns/z", "/ns0/k", "/ns0/z",
	}, etcdKeys(remaining))
}

func TestRepository_DeleteRangeKeys_LeavesSiblingOutsideTheRange(t *testing.T) {
	t.Parallel()

	repo := seedSiblings(t)
	ctx := t.Context()

	// From "/ns/" on: "/ns-x/…" sorts below the start and must survive, though
	// storage keeps it after "ns".
	deleted, _, err := repo.DeleteRangeKeys(ctx, domaintest.KeyRange([]byte("/ns/"), nil), false)
	require.NoError(t, err)
	assert.Equal(t, []string{"/ns/a", "/ns/k", "/ns/z", "/ns0/k", "/ns0/z"}, etcdKeys(deleted))

	remaining, _, err := repo.RangeQuery(ctx, domaintest.NamespaceKeyRange("ns-x"), 0, 0, true)
	require.NoError(t, err)
	assert.Len(t, remaining, 2)
}

func TestRepository_RangeQuery_HistoricalAcrossNamespaces(t *testing.T) {
	t.Parallel()

	repo := seedSiblings(t)
	ctx := t.Context()

	before, err := repo.CurrentRevisionValue(ctx)
	require.NoError(t, err)

	_, _, err = repo.PutKey(ctx, "ns-x", "/k", []byte("new"), domain.LeaseAssignment{})
	require.NoError(t, err)

	_, _, err = repo.PutKey(ctx, "ns", "/later", []byte("new"), domain.LeaseAssignment{})
	require.NoError(t, err)

	got, _, err := repo.RangeQuery(ctx, domaintest.KeyRange([]byte("/ns"), []byte("/ns0")), 0, before, false)
	require.NoError(t, err)

	assert.Equal(t, []string{"/ns-x/k", "/ns-x/z", "/ns/a", "/ns/k", "/ns/z"}, etcdKeys(got),
		"a key created after the revision is absent")
	require.NotEmpty(t, got)
	assert.Equal(t, []byte("v"), got[0].Value, "the value as of the revision")
}

func TestRepository_DeleteRangeKeys_LockOnlyWhereKeysAreTouched(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		keys        domain.KeyRange
		errIs       error
		wantDeleted []string
	}{
		{
			// "/ns" decodes to namespace ns, but the range only reaches
			// "/ns-x/…", which sorts below "/ns/".
			name:        "range from a bare locked namespace reaching only its sibling",
			keys:        domaintest.KeyRange([]byte("/ns"), []byte("/ns/")),
			wantDeleted: []string{"/ns-x/k", "/ns-x/z"},
		},
		{
			name:  "range reaching a key of the locked namespace",
			keys:  domaintest.KeyRange([]byte("/ns"), []byte("/ns/b")),
			errIs: domain.ErrNamespaceLocked,
		},
		{
			name:  "range confined to the locked namespace and holding no key",
			keys:  domaintest.KeyRange([]byte("/ns/x"), []byte("/ns/y")),
			errIs: domain.ErrNamespaceLocked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, _ := newRepo(t)
			ctx := t.Context()

			for _, ns := range []string{"ns", "ns-x"} {
				seedNamespace(t, nsr, ns)

				for _, path := range []string{"/a", "/k", "/z"} {
					if ns == "ns-x" && path == "/a" {
						continue
					}

					_, _, err := repo.PutKey(ctx, ns, path, []byte("v"), domain.LeaseAssignment{})
					require.NoError(t, err)
				}
			}

			require.NoError(t, nsr.LockNamespace(ctx, "ns"))

			deleted, _, err := repo.DeleteRangeKeys(ctx, tt.keys, false)
			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Empty(t, deleted)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantDeleted, etcdKeys(deleted))
		})
	}
}
