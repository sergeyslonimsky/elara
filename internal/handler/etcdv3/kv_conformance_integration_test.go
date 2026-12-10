//go:build integration

// Ш0 baseline (plans/etcd-usecase-decoupling/plan.md): a real round-trip
// suite through clientv3 against the actual etcd-compatible gRPC server,
// not the stub-repo-based unit tests in kv_server_test.go. This captures
// current KV wire-protocol behavior so Ш1 (moving Put/Range/DeleteRange
// onto the usecase layer) has a byte-for-byte baseline to diff against.
//
// Lock recipes are exercised via raw Txn compare-and-swap, not clientv3's
// concurrency package: that package requires lease sessions, and
// LeaseServer isn't registered by service.EtcdRoutes (see plan's
// Верификация section — leases are explicitly out of scope here).
package etcdv3_test

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/sergeyslonimsky/elara/internal/storage"
	itest "github.com/sergeyslonimsky/elara/test/integration"
)

func TestIntegration_KVConformance_PutGetByteIdentity(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	// Binary, non-UTF8 payload — etcd values are opaque bytes, not
	// necessarily JSON/text (locks, leader-election payloads, etc).
	value := []byte{0x00, 0xFF, 0xFE, 'h', 'i', 0x00}

	_, err := cli.Put(ctx, "/prod/bin.dat", string(value))
	require.NoError(t, err)

	resp, err := cli.Get(ctx, "/prod/bin.dat")
	require.NoError(t, err)
	require.Len(t, resp.Kvs, 1)
	assert.Equal(t, value, resp.Kvs[0].Value, "value must round-trip byte-for-byte")
	assert.Equal(t, "/prod/bin.dat", string(resp.Kvs[0].Key))
}

func TestIntegration_KVConformance_NamespaceAutoVivify(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	// "never-seeded" was never created via NamespaceRepo. Unlike the
	// ConnectRPC path, an etcd Put into it succeeds — any prefix is writable
	// in etcd — and registers the namespace, so the keys are visible to
	// operators in the UI, not only to etcd clients.
	_, err := cli.Put(ctx, "/never-seeded/x.json", `{"a":1}`)
	require.NoError(t, err, "unseeded namespaces auto-vivify on etcd Put")

	resp, err := cli.Get(ctx, "/never-seeded/x.json")
	require.NoError(t, err)
	require.Len(t, resp.Kvs, 1)
	assert.Equal(t, `{"a":1}`, string(resp.Kvs[0].Value))

	ns, err := s.Adapters.NamespaceRepo.Get(ctx, "never-seeded")
	require.NoError(t, err, "the first etcd Put registers the namespace")
	assert.Equal(t, "never-seeded", ns.Name)
	assert.False(t, ns.Locked)

	// A put op inside Txn goes through the same write path.
	_, err = cli.Txn(ctx).Then(clientv3.OpPut("/txn-seeded/x.json", `{"a":1}`)).Commit()
	require.NoError(t, err)

	_, err = s.Adapters.NamespaceRepo.Get(ctx, "txn-seeded")
	require.NoError(t, err, "a Txn put registers the namespace")

	// Any name an etcd key segment can hold is a namespace name (ADR 0005), so
	// a prefix outside the old DNS-label style registers too.
	_, err = cli.Put(ctx, "/Not_Canonical/x.json", `{"a":1}`)
	require.NoError(t, err)

	_, err = s.Adapters.NamespaceRepo.Get(ctx, "Not_Canonical")
	require.NoError(t, err, "a non-canonical prefix registers its namespace")

	// A prefix the registry cannot hold ("*" means every namespace) is still
	// writable, but stays unregistered.
	_, err = cli.Put(ctx, "/*/x.json", `{"a":1}`)
	require.NoError(t, err, "an unregistrable prefix keeps etcd write semantics")

	_, err = s.Adapters.NamespaceRepo.Get(ctx, "*")
	require.ErrorIs(t, err, storage.ErrResourceNotFound)
}

func TestIntegration_KVConformance_PrefixRange(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	keys := []string{"/prod/svc/a.json", "/prod/svc/b.json", "/prod/svc/c/d.json"}
	for _, k := range keys {
		_, err := cli.Put(ctx, k, k)
		require.NoError(t, err)
	}
	// Outside the prefix — must not be returned.
	_, err := cli.Put(ctx, "/prod/other.json", "excluded")
	require.NoError(t, err)

	resp, err := cli.Get(ctx, "/prod/svc/", clientv3.WithPrefix())
	require.NoError(t, err)

	got := make([]string, 0, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		got = append(got, string(kv.Key))
	}
	assert.ElementsMatch(t, keys, got)
}

func TestIntegration_KVConformance_NamespacePrefixExcludesSiblingNamespace(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	keys := []string{"/ns/a.json", "/ns/b/c.json"}
	for _, k := range keys {
		_, err := cli.Put(ctx, k, k)
		require.NoError(t, err)
	}
	// A sibling namespace whose name extends "ns" sorts between "/ns/" and
	// the prefix end "/ns0" by namespace name, but its keys lie outside the
	// "/ns/" key prefix — it must not be returned.
	_, err := cli.Put(ctx, "/ns-x/a.json", "excluded")
	require.NoError(t, err)

	resp, err := cli.Get(ctx, "/ns/", clientv3.WithPrefix())
	require.NoError(t, err)

	got := make([]string, 0, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		got = append(got, string(kv.GetKey()))
	}
	assert.ElementsMatch(t, keys, got)
}

func TestIntegration_KVConformance_FullKeyspaceScan(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	// range_end == \x00 (clientv3.WithFromKey) means "every key >= start",
	// crossing namespace boundaries — distinct from a single-namespace
	// prefix range.
	_, err := cli.Put(ctx, "/prod/a.json", "prod-a")
	require.NoError(t, err)
	_, err = cli.Put(ctx, "/staging/a.json", "staging-a")
	require.NoError(t, err)

	resp, err := cli.Get(ctx, "/prod/a.json", clientv3.WithFromKey())
	require.NoError(t, err)

	got := make([]string, 0, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		got = append(got, string(kv.Key))
	}
	assert.Contains(t, got, "/prod/a.json")
	assert.Contains(t, got, "/staging/a.json", "scanAll must cross namespace boundaries")
}

func TestIntegration_KVConformance_HistoricalReadByRevision(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	putV1, err := cli.Put(ctx, "/prod/versioned.json", "v1")
	require.NoError(t, err)
	rev1 := putV1.Header.Revision

	_, err = cli.Put(ctx, "/prod/versioned.json", "v2")
	require.NoError(t, err)

	// Read at the historical revision must return the old value, not the
	// current one.
	resp, err := cli.Get(ctx, "/prod/versioned.json", clientv3.WithRev(rev1))
	require.NoError(t, err)
	require.Len(t, resp.Kvs, 1)
	assert.Equal(t, "v1", string(resp.Kvs[0].Value))

	current, err := cli.Get(ctx, "/prod/versioned.json")
	require.NoError(t, err)
	require.Len(t, current.Kvs, 1)
	assert.Equal(t, "v2", string(current.Kvs[0].Value))
}

func TestIntegration_KVConformance_PrevKv(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	_, err := cli.Put(ctx, "/prod/prevkv.json", "before")
	require.NoError(t, err)

	putResp, err := cli.Put(ctx, "/prod/prevkv.json", "after", clientv3.WithPrevKV())
	require.NoError(t, err)
	require.NotNil(t, putResp.PrevKv, "PrevKv must be populated on overwrite")
	assert.Equal(t, "before", string(putResp.PrevKv.Value))

	delResp, err := cli.Delete(ctx, "/prod/prevkv.json", clientv3.WithPrevKV())
	require.NoError(t, err)
	require.Len(t, delResp.PrevKvs, 1)
	assert.Equal(t, "after", string(delResp.PrevKvs[0].Value))
}

// TestIntegration_KVConformance_TxnCompareAndSwap exercises the CAS pattern
// distributed locks are built on (compare mod_revision, then put/get) — the
// primitive underneath lock recipes, given lease-based sessions aren't
// available on this server (see file doc comment).
func TestIntegration_KVConformance_TxnCompareAndSwap(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	putResp, err := cli.Put(ctx, "/prod/lock.key", "v1")
	require.NoError(t, err)
	rev := putResp.Header.Revision

	// Compare against the correct mod_revision — must succeed.
	txnResp, err := cli.Txn(ctx).
		If(clientv3.Compare(clientv3.ModRevision("/prod/lock.key"), "=", rev)).
		Then(clientv3.OpPut("/prod/lock.key", "v2")).
		Commit()
	require.NoError(t, err)
	assert.True(t, txnResp.Succeeded)

	// Same (now stale) revision must fail — this is the CAS guarantee a
	// lock recipe depends on to avoid two holders succeeding at once.
	staleResp, err := cli.Txn(ctx).
		If(clientv3.Compare(clientv3.ModRevision("/prod/lock.key"), "=", rev)).
		Then(clientv3.OpPut("/prod/lock.key", "v3")).
		Commit()
	require.NoError(t, err)
	assert.False(t, staleResp.Succeeded, "stale compare must not succeed")

	get, err := cli.Get(ctx, "/prod/lock.key")
	require.NoError(t, err)
	require.Len(t, get.Kvs, 1)
	assert.Equal(t, "v2", string(get.Kvs[0].Value), "the failed Txn must not have applied its Then ops")
}

// TestIntegration_KVConformance_TxnCompareAndSwap_Concurrent races N clients
// doing the create-if-absent CAS pattern against the same key. Exactly one may
// win: the compare and the write share one transaction (see
// usecase/config.Txn), so no second racer can observe CreateRevision==0 after
// the first one's write has landed.
//
// More than one winner means the compare and the write are no longer in one
// transaction — the guarantee every lock recipe built on this key is relying on.
func TestIntegration_KVConformance_TxnCompareAndSwap_Concurrent(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const racers = 8

	var wins atomic.Int32

	results := make(chan error, racers)
	for range racers {
		go func() {
			resp, err := cli.Txn(ctx).
				If(clientv3.Compare(clientv3.CreateRevision("/prod/racer.key"), "=", 0)).
				Then(clientv3.OpPut("/prod/racer.key", "winner")).
				Commit()
			if err != nil {
				results <- err

				return
			}

			if resp.Succeeded {
				wins.Add(1)
			}

			results <- nil
		}()
	}

	for range racers {
		require.NoError(t, <-results)
	}

	assert.Equal(
		t,
		int32(1),
		wins.Load(),
		"more than one winner means the compare and the write are no longer in one transaction",
	)

	get, err := cli.Get(ctx, "/prod/racer.key")
	require.NoError(t, err)
	require.Len(t, get.Kvs, 1)
	assert.Equal(t, "winner", string(get.Kvs[0].Value))
}

// TestIntegration_KVConformance_ReadOnlyTxnIsOneSnapshot races a writer that
// always sets a group of keys to one value in one transaction against a
// read-only Txn that ranges every key of the group. etcd serves a Txn from one
// revision, so the reader must never see the group split.
//
// A split group means the reads joined separate read transactions and a write
// committed between them — exactly what reading related keys through one Txn,
// rather than several Range calls, is supposed to rule out. The group is wide
// so that the window between the first and the last read is wide enough for a
// commit to land in it.
func TestIntegration_KVConformance_ReadOnlyTxnIsOneSnapshot(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const (
		groupSize = 16
		reads     = 500
	)

	keys := make([]string, groupSize)
	for i := range keys {
		keys[i] = "/prod/group." + strconv.Itoa(i)
	}

	putAll := func(ctx context.Context, v string) error {
		ops := make([]clientv3.Op, 0, len(keys))
		for _, k := range keys {
			ops = append(ops, clientv3.OpPut(k, v))
		}

		_, err := cli.Txn(ctx).Then(ops...).Commit()

		return err
	}

	require.NoError(t, putAll(ctx, "0"))

	writerCtx, stopWriter := context.WithCancel(ctx)
	writerDone := make(chan error, 1)

	go func() {
		for i := 1; writerCtx.Err() == nil; i++ {
			if err := putAll(writerCtx, strconv.Itoa(i)); err != nil && writerCtx.Err() == nil {
				writerDone <- err

				return
			}
		}

		writerDone <- nil
	}()

	gets := make([]clientv3.Op, 0, len(keys))
	for _, k := range keys {
		gets = append(gets, clientv3.OpGet(k))
	}

	for range reads {
		resp, err := cli.Txn(ctx).Then(gets...).Commit()
		require.NoError(t, err)
		require.Len(t, resp.Responses, len(keys))

		first := resp.Responses[0].GetResponseRange().GetKvs()
		require.Len(t, first, 1)

		for i, r := range resp.Responses[1:] {
			kvs := r.GetResponseRange().GetKvs()
			require.Len(t, kvs, 1)
			require.Equal(
				t,
				string(first[0].GetValue()),
				string(kvs[0].GetValue()),
				"a read-only Txn saw the group split at key %d: its reads came from different revisions",
				i+1,
			)
		}
	}

	stopWriter()
	require.NoError(t, <-writerDone)
}
