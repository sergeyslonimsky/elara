//go:build integration

// Watch delivery under concurrent writers, through clientv3 against the real
// etcd-compatible gRPC server: transactions commit one after another, but
// publish after their commit, so without ordering a later revision can reach
// the watcher first and the earlier one is then dropped as already sent.
package etcdv3_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

func TestIntegration_WatchConcurrentWritersDeliverEveryRevisionInOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		writers int
		puts    int
	}{
		{name: "two writers", writers: 2, puts: 50},
		{name: "many writers", writers: 16, puts: 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			cli := s.StartEtcd(t)
			ctx := t.Context()
			prefix := "/order/"

			start, err := cli.Get(ctx, prefix, clientv3.WithPrefix())
			require.NoError(t, err)

			from := start.Header.GetRevision() + 1
			total := tt.writers * tt.puts

			wch := cli.Watch(ctx, prefix, clientv3.WithPrefix(), clientv3.WithRev(from))

			var wg sync.WaitGroup

			for w := range tt.writers {
				wg.Go(func() {
					for i := range tt.puts {
						_, err := cli.Put(ctx, fmt.Sprintf("%sw%d/k%d", prefix, w, i), "v")
						if err != nil {
							t.Errorf("writer %d put %d: %v", w, i, err)

							return
						}
					}
				})
			}

			got := make([]int64, 0, total)
			timeout := time.After(30 * time.Second)

			for len(got) < total {
				select {
				case resp, ok := <-wch:
					require.True(t, ok, "watch closed after %d of %d revisions", len(got), total)
					require.NoError(t, resp.Err())

					for _, ev := range resp.Events {
						got = append(got, ev.Kv.ModRevision)
					}
				case <-timeout:
					require.Failf(t, "timed out", "received %d of %d revisions", len(got), total)
				}
			}

			wg.Wait()

			want := make([]int64, total)
			for i := range want {
				want[i] = from + int64(i)
			}

			require.Equal(t, want, got, "every revision exactly once, in order, without gaps")
		})
	}
}
