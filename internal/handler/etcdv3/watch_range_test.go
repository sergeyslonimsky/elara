package etcdv3_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// A range starting at a bare "/ns" is not confined to ns: "/ns-x/…" sorts
// between "/ns" and "/ns/…" in etcd order. The watch must subscribe to every
// namespace for it and deliver the sibling's events, filtering by range only.
func TestWatchServer_BareNamespaceRange_DeliversSiblingEvents(t *testing.T) {
	t.Parallel()

	pub := &fakeWatchPublisher{}
	ws := etcdv3.NewWatchServer(&fakeWatchRepo{rev: 3}, pub, testAuthz())

	ctx, cancel := context.WithCancel(
		authctx.WithPrincipal(context.Background(), scoped([]string{"*"}, domain.RoleReader)),
	)
	stream := newFakeStream(ctx)

	done := make(chan error, 1)
	go func() { done <- ws.Watch(stream) }()

	stream.pushReq(&etcdserverpb.WatchRequest{
		RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
			CreateRequest: &etcdserverpb.WatchCreateRequest{Key: []byte("/ns"), RangeEnd: []byte("/ns/z")},
		},
	})

	resps := waitForResps(t, stream, 1)
	waitForSubscriptions(t, pub, 1)
	require.True(t, resps[0].GetCreated())

	for _, ev := range []struct {
		ns, path string
		rev      int64
	}{
		{"ns-x", "/a", 4}, // inside the range
		{"ns", "/z", 5},   // at the exclusive end: dropped
		{"ns", "/a", 6},   // inside the range
	} {
		pub.push(domain.WatchEvent{
			Type: domain.EventTypeCreated, Path: ev.path, Namespace: ev.ns, Revision: ev.rev,
			Config: &domain.Config{
				Path: ev.path, Namespace: ev.ns, Content: "v", Revision: ev.rev, CreateRevision: ev.rev, Version: 1,
			},
		})
	}

	eventKeys := func() []string {
		var keys []string

		for _, resp := range stream.snapshotResps() {
			for _, ev := range resp.GetEvents() {
				keys = append(keys, string(ev.GetKv().GetKey()))
			}
		}

		return keys
	}

	require.Eventually(t, func() bool { return len(eventKeys()) >= 2 }, time.Second, 5*time.Millisecond)

	cancel()
	awaitWatchExit(t, done)

	assert.Equal(t, []string{"/ns-x/a", "/ns/a"}, eventKeys())
}
