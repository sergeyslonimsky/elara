package config_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
	namespacerepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/namespace"
)

// seedWalkStore writes keys across two namespaces: an overwritten key, a
// leased key and an empty value.
func seedWalkStore(t *testing.T, repo *configrepo.Repository, nsr *namespacerepo.Repository) {
	t.Helper()

	ctx := t.Context()
	seedNamespace(t, nsr, "prod")
	seedNamespace(t, nsr, "dev")

	puts := []struct {
		ns, path string
		value    []byte
		lease    int64
	}{
		{ns: "prod", path: "/a", value: []byte("one")},
		{ns: "prod", path: "/b", value: []byte("two"), lease: 9},
		{ns: "dev", path: "/empty", value: []byte{}},
		{ns: "prod", path: "/a", value: []byte("uno")},
		{ns: "dev", path: "/x", value: []byte("x")},
	}
	for _, p := range puts {
		_, _, err := repo.PutKey(ctx, p.ns, p.path, p.value, domain.LeaseAssignment{ID: p.lease})
		require.NoError(t, err)
	}
}

func TestRepository_WalkKVs(t *testing.T) {
	t.Parallel()

	errStop := errors.New("stop")

	tests := []struct {
		name string
		seed func(t *testing.T, repo *configrepo.Repository, nsr *namespacerepo.Repository)
		// visitErr is returned by every visit.
		visitErr error
		// wantVisits is how many times visit is called.
		wantVisits int
		errIs      error
		wantErr    string
	}{
		{
			name:       "visits what a full range query returns, in etcd order",
			seed:       seedWalkStore,
			wantVisits: 4,
		},
		{
			name:       "a visit error stops the walk and is returned",
			seed:       seedWalkStore,
			visitErr:   errStop,
			wantVisits: 1,
			errIs:      errStop,
			wantErr:    "walk kvs: stop",
		},
		{
			name:       "an empty store visits nothing",
			seed:       func(*testing.T, *configrepo.Repository, *namespacerepo.Repository) {},
			wantVisits: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, _ := newRepo(t)
			tt.seed(t, repo, nsr)
			ctx := t.Context()

			var got []*domain.KVPair

			err := repo.WalkKVs(ctx, func(kv *domain.KVPair) error {
				// The value aliases db memory and is only valid during the
				// call, so keep a copy.
				c := *kv
				c.Value = bytes.Clone(kv.Value)
				got = append(got, &c)

				return tt.visitErr
			})

			assert.Len(t, got, tt.wantVisits)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)

			full, err := domain.NewKeyRange(nil, nil)
			require.NoError(t, err)

			want, more, err := repo.RangeQuery(ctx, full, 0, 0, false)
			require.NoError(t, err)
			require.False(t, more)

			if len(want) == 0 {
				assert.Empty(t, got)

				return
			}
			assert.Equal(t, want, got)
		})
	}
}
