//go:build integration

// Revision semantics of multi-key writes through clientv3 against the real
// etcd-compatible gRPC server: etcd commits a transaction or a multi-key
// delete at one revision, and a watcher receives that revision as one
// WatchResponse.
package etcdv3_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// typedKey is the part of a watch event these tests compare.
type typedKey struct {
	Type mvccpb.Event_EventType
	Key  string
}

// nextWatchResponse returns the next response carrying events.
func nextWatchResponse(t *testing.T, ch clientv3.WatchChan) clientv3.WatchResponse {
	t.Helper()

	select {
	case resp, ok := <-ch:
		require.True(t, ok, "watch channel closed")
		require.NoError(t, resp.Err())

		return resp
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for a watch response")

		return clientv3.WatchResponse{}
	}
}

func typedKeys(resp clientv3.WatchResponse) []typedKey {
	out := make([]typedKey, 0, len(resp.Events))
	for _, ev := range resp.Events {
		out = append(out, typedKey{Type: ev.GetType(), Key: string(ev.GetKv().GetKey())})
	}

	return out
}

func TestIntegration_RevisionConformance_TxnSpendsOneRevision(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const prefix = "/txnrev/"

	seed, err := cli.Put(ctx, prefix+"seed", "v")
	require.NoError(t, err)

	before := seed.Header.GetRevision()

	resp, err := cli.Txn(ctx).Then(
		clientv3.OpPut(prefix+"a", "1"),
		clientv3.OpPut(prefix+"b", "2"),
		clientv3.OpPut(prefix+"c", "3"),
	).Commit()
	require.NoError(t, err)
	require.True(t, resp.Succeeded)
	assert.Equal(t, before+1, resp.Header.GetRevision(), "a transaction advances the revision by exactly one")

	got, err := cli.Get(ctx, prefix, clientv3.WithPrefix())
	require.NoError(t, err)
	assert.Equal(t, before+1, got.Header.GetRevision())
	require.Len(t, got.Kvs, 4)

	for _, kv := range got.Kvs {
		if string(kv.GetKey()) == prefix+"seed" {
			continue
		}

		assert.Equal(t, before+1, kv.GetModRevision(), "mod revision of %s", kv.GetKey())
		assert.Equal(t, before+1, kv.GetCreateRevision(), "create revision of %s", kv.GetKey())
	}
}

func TestIntegration_RevisionConformance_DeleteRangeReplaysAsOneResponse(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const prefix = "/delrev/"

	var before int64

	for _, key := range []string{"a", "b", "c"} {
		put, err := cli.Put(ctx, prefix+key, "v")
		require.NoError(t, err)

		before = put.Header.GetRevision()
	}

	del, err := cli.Delete(ctx, prefix, clientv3.WithPrefix())
	require.NoError(t, err)
	assert.Equal(t, int64(3), del.Deleted)
	assert.Equal(t, before+1, del.Header.GetRevision(), "a multi-key delete advances the revision by exactly one")

	// Replay from the delete's revision: the revision held three changes, all
	// of which must survive in history and arrive together.
	watchCh := cli.Watch(ctx, prefix, clientv3.WithPrefix(), clientv3.WithRev(before+1))

	resp := nextWatchResponse(t, watchCh)
	assert.Equal(t, before+1, resp.Header.GetRevision())
	assert.Equal(t, []typedKey{
		{Type: mvccpb.DELETE, Key: prefix + "a"},
		{Type: mvccpb.DELETE, Key: prefix + "b"},
		{Type: mvccpb.DELETE, Key: prefix + "c"},
	}, typedKeys(resp), "every deleted key in one response")

	for _, ev := range resp.Events {
		assert.Equal(t, before+1, ev.GetKv().GetModRevision(), "delete revision of %s", ev.GetKv().GetKey())
	}
}

func TestIntegration_RevisionConformance_LiveWatchReceivesTxnAsOneResponse(t *testing.T) {
	t.Parallel()

	s := itest.New(t)
	cli := s.StartEtcd(t)
	ctx := t.Context()

	const prefix = "/livetxn/"

	watchCh := cli.Watch(ctx, prefix, clientv3.WithPrefix(), clientv3.WithCreatedNotify())
	awaitCreated(t, watchCh)

	// Op order differs from key order, so the response has to follow the ops.
	txn, err := cli.Txn(ctx).Then(
		clientv3.OpPut(prefix+"c", "1"),
		clientv3.OpPut(prefix+"a", "2"),
		clientv3.OpPut(prefix+"b", "3"),
	).Commit()
	require.NoError(t, err)

	resp := nextWatchResponse(t, watchCh)
	txnRev := txn.Header.GetRevision()
	assert.Equal(t, txnRev, resp.Header.GetRevision())
	assert.Equal(t, []typedKey{
		{Type: mvccpb.PUT, Key: prefix + "c"},
		{Type: mvccpb.PUT, Key: prefix + "a"},
		{Type: mvccpb.PUT, Key: prefix + "b"},
	}, typedKeys(resp), "the whole transaction in one response, in op order")

	for _, ev := range resp.Events {
		assert.Equal(t, txnRev, ev.GetKv().GetModRevision(), "mod revision of %s", ev.GetKv().GetKey())
	}
}
