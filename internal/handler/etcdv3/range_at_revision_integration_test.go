//go:build integration

// Point-in-time reads through clientv3 against the real etcd-compatible gRPC
// server: a Get at revision R answers with the key space exactly as it was at
// R — keys deleted since are still there, keys created since are not, and
// every field is the one the key had at R.
package etcdv3_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// kvAtRev is the part of a returned key-value these tests compare.
type kvAtRev struct {
	Key            string
	Value          string
	Version        int64
	CreateRevision int64
	ModRevision    int64
	Lease          int64
}

func kvsAtRev(resp *clientv3.GetResponse) []kvAtRev {
	out := make([]kvAtRev, 0, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		out = append(out, kvAtRev{
			Key:            string(kv.GetKey()),
			Value:          string(kv.GetValue()),
			Version:        kv.GetVersion(),
			CreateRevision: kv.GetCreateRevision(),
			ModRevision:    kv.GetModRevision(),
			Lease:          kv.GetLease(),
		})
	}

	return out
}

func TestIntegration_RangeAtRevision_DeletedKeyStillVisible(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/rar-deleted.json"

	p1, err := cli.Put(ctx, key, "v1")
	require.NoError(t, err)
	p2, err := cli.Put(ctx, key, "v2")
	require.NoError(t, err)
	d, err := cli.Delete(ctx, key)
	require.NoError(t, err)

	r1 := p1.Header.GetRevision()
	r2 := p2.Header.GetRevision()

	resp, err := cli.Get(ctx, key, clientv3.WithRev(r2))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key: key, Value: "v2", Version: 2, CreateRevision: r1, ModRevision: r2,
	}}, kvsAtRev(resp))

	resp, err = cli.Get(ctx, key, clientv3.WithRev(r1))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key: key, Value: "v1", Version: 1, CreateRevision: r1, ModRevision: r1,
	}}, kvsAtRev(resp))

	resp, err = cli.Get(ctx, key, clientv3.WithRev(d.Header.GetRevision()))
	require.NoError(t, err)
	assert.Empty(t, resp.Kvs)
}

func TestIntegration_RangeAtRevision_AbsentBetweenDeleteAndRecreate(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/rar-recreated.json"

	p1, err := cli.Put(ctx, key, "old")
	require.NoError(t, err)
	_, err = cli.Delete(ctx, key)
	require.NoError(t, err)
	// An unrelated write moves the revision on while the key is absent.
	gap, err := cli.Put(ctx, "/prod/rar-recreated-other.json", "x")
	require.NoError(t, err)
	p2, err := cli.Put(ctx, key, "new")
	require.NoError(t, err)

	resp, err := cli.Get(ctx, key, clientv3.WithRev(gap.Header.GetRevision()))
	require.NoError(t, err)
	assert.Empty(t, resp.Kvs, "key is absent between its delete and its re-create")
	assert.Zero(t, resp.Count)

	resp, err = cli.Get(ctx, key, clientv3.WithRev(p1.Header.GetRevision()))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key: key, Value: "old", Version: 1,
		CreateRevision: p1.Header.GetRevision(), ModRevision: p1.Header.GetRevision(),
	}}, kvsAtRev(resp))

	resp, err = cli.Get(ctx, key, clientv3.WithRev(p2.Header.GetRevision()))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key: key, Value: "new", Version: 1,
		CreateRevision: p2.Header.GetRevision(), ModRevision: p2.Header.GetRevision(),
	}}, kvsAtRev(resp))
}

// seedMixedPrefix puts four keys under prefix, deletes two of them and creates
// a fifth after the returned revision R, at which all four first keys existed.
func seedMixedPrefix(t *testing.T, cli *clientv3.Client, prefix string) (int64, []kvAtRev) {
	t.Helper()

	ctx := t.Context()
	want := make([]kvAtRev, 0, 4)

	var r int64

	for _, name := range []string{"a", "b", "c", "d"} {
		p, err := cli.Put(ctx, prefix+name, name)
		require.NoError(t, err)

		r = p.Header.GetRevision()
		want = append(want, kvAtRev{
			Key: prefix + name, Value: name, Version: 1, CreateRevision: r, ModRevision: r,
		})
	}

	_, err := cli.Put(ctx, prefix+"aa", "created after R")
	require.NoError(t, err)
	_, err = cli.Delete(ctx, prefix+"a")
	require.NoError(t, err)
	_, err = cli.Delete(ctx, prefix+"c")
	require.NoError(t, err)

	return r, want
}

func TestIntegration_RangeAtRevision_PrefixLimit(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)

	const prefix = "/prod/rar-limit/"

	r, want := seedMixedPrefix(t, cli, prefix)

	resp, err := cli.Get(t.Context(), prefix, clientv3.WithPrefix(), clientv3.WithRev(r), clientv3.WithLimit(2))
	require.NoError(t, err)
	assert.Equal(t, want[:2], kvsAtRev(resp))
	assert.True(t, resp.More, "a third key existed at R")

	resp, err = cli.Get(t.Context(), prefix, clientv3.WithPrefix(), clientv3.WithRev(r))
	require.NoError(t, err)
	assert.Equal(t, want, kvsAtRev(resp))
	assert.False(t, resp.More)
	assert.Equal(t, int64(4), resp.Count)
}

func TestIntegration_RangeAtRevision_PrefixCountOnly(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)

	const prefix = "/prod/rar-count/"

	r, _ := seedMixedPrefix(t, cli, prefix)

	resp, err := cli.Get(t.Context(), prefix, clientv3.WithPrefix(), clientv3.WithRev(r), clientv3.WithCountOnly())
	require.NoError(t, err)
	assert.Empty(t, resp.Kvs)
	assert.Equal(t, int64(4), resp.Count, "four keys existed at R")

	resp, err = cli.Get(t.Context(), prefix, clientv3.WithPrefix(), clientv3.WithCountOnly())
	require.NoError(t, err)
	assert.Equal(t, int64(3), resp.Count, "b, d and aa exist now")
}

func TestIntegration_RangeAtRevision_LeaseAtRevision(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const key = "/prod/rar-lease.json"

	grant, err := cli.Grant(ctx, 600)
	require.NoError(t, err)

	p1, err := cli.Put(ctx, key, "leased", clientv3.WithLease(grant.ID))
	require.NoError(t, err)
	p2, err := cli.Put(ctx, key, "detached")
	require.NoError(t, err)

	r1 := p1.Header.GetRevision()
	r2 := p2.Header.GetRevision()

	resp, err := cli.Get(ctx, key, clientv3.WithRev(r1))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key: key, Value: "leased", Version: 1, CreateRevision: r1, ModRevision: r1, Lease: int64(grant.ID),
	}}, kvsAtRev(resp))

	resp, err = cli.Get(ctx, key, clientv3.WithRev(r2))
	require.NoError(t, err)
	assert.Equal(t, []kvAtRev{{
		Key: key, Value: "detached", Version: 2, CreateRevision: r1, ModRevision: r2,
	}}, kvsAtRev(resp))
}
