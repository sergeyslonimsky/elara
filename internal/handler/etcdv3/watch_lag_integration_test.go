//go:build integration

// A watcher that stops reading falls behind the publisher. It must not lose
// events: once it reads again it receives every revision in order, caught up
// from the revision log — or, if a compaction removed what it needs, it is
// cancelled with the compact revision, as etcd does.
//
// clientv3 buffers a watch stream without bound, so it never stops reading; the
// tests drive the raw gRPC Watch stream instead and simply do not call Recv
// while the writes go through. Large values fill the stream's flow-control
// window after a few responses, so the server's sends block and the
// publisher's buffer for the watcher fills up.
package etcdv3_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// lagRevisions is well past what the stream's flow-control window and the
// publisher's per-subscriber buffer (100 revisions) hold together.
const lagRevisions = 400

func TestIntegration_WatchThatFallsBehindCatchesUp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// retain, when set, runs the history pruner keeping that many
		// revisions, and waits for it to compact past the watcher's catch-up
		// point before the watcher resumes reading.
		retain int64
	}{
		{name: "every revision arrives in order once it reads again"},
		{name: "a compacted catch-up point cancels the watch", retain: 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var s *itest.Suite
			if tt.retain > 0 {
				s = newRetentionSuite(t, tt.retain)
			} else {
				s = itest.New(t)
			}

			cli := s.StartEtcd(t)
			ctx := t.Context()
			prefix := "/lag/"

			// A watcher that silently stopped would leave Recv waiting forever.
			streamCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()

			stream, err := etcdserverpb.NewWatchClient(fixedWindowConn(t, cli.Endpoints()[0])).Watch(streamCtx)
			require.NoError(t, err)

			require.NoError(t, stream.Send(&etcdserverpb.WatchRequest{
				RequestUnion: &etcdserverpb.WatchRequest_CreateRequest{
					CreateRequest: &etcdserverpb.WatchCreateRequest{
						Key:      []byte(prefix),
						RangeEnd: []byte(clientv3.GetPrefixRangeEnd(prefix)),
					},
				},
			}))

			created, err := stream.Recv()
			require.NoError(t, err)
			require.True(t, created.GetCreated())

			first := created.GetHeader().GetRevision() + 1
			last := writeConcurrently(t, cli, prefix, lagRevisions)

			compacted := last - tt.retain
			if tt.retain > 0 {
				awaitCompacted(t, s, compacted)
			}

			got, compactRevision := readUntil(t, stream, int(last-first+1))

			if tt.retain > 0 {
				require.Equal(t, compacted, compactRevision, "cancelled with the compact revision")
				require.Less(t, len(got), lagRevisions, "the watcher had fallen behind")
			} else {
				require.Zero(t, compactRevision, "the watch was cancelled")
			}

			for i, rev := range got {
				require.Equal(t, first+int64(i), rev, "revisions in order and without gaps")
			}
		})
	}
}

// fixedWindowConn dials addr with fixed flow-control windows. Setting them
// turns off grpc-go's bandwidth estimation, which would otherwise widen the
// window of a stream nobody reads and let the server send on; with it off, the
// server's sends block until the test reads.
func fixedWindowConn(t *testing.T, addr string) *grpc.ClientConn {
	t.Helper()

	const window = 64 << 10

	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithInitialWindowSize(window),
		grpc.WithInitialConnWindowSize(window),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// writeConcurrently puts n large values under prefix and returns the last
// revision written.
func writeConcurrently(t *testing.T, cli *clientv3.Client, prefix string, n int) int64 {
	t.Helper()

	const writers = 8

	value := strings.Repeat("v", 8<<10)

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		last int64
	)

	for w := range writers {
		wg.Go(func() {
			for i := w; i < n; i += writers {
				resp, err := cli.Put(t.Context(), fmt.Sprintf("%sk%d", prefix, i), value)
				if err != nil {
					t.Errorf("put %d: %v", i, err)

					return
				}

				mu.Lock()
				last = max(last, resp.Header.GetRevision())
				mu.Unlock()
			}
		})
	}

	wg.Wait()

	return last
}

// readUntil reads the stream until want events arrived or the watch was
// cancelled, and returns the events' revisions and the compact revision of the
// cancellation, if any.
func readUntil(t *testing.T, stream etcdserverpb.Watch_WatchClient, want int) ([]int64, int64) {
	t.Helper()

	got := make([]int64, 0, want)

	for len(got) < want {
		resp, err := stream.Recv()
		require.NoError(t, err)

		for _, ev := range resp.GetEvents() {
			got = append(got, ev.GetKv().GetModRevision())
		}

		if resp.GetCanceled() {
			return got, resp.GetCompactRevision()
		}
	}

	return got, 0
}
