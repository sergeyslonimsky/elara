package watch_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	watchadapter "github.com/sergeyslonimsky/elara/internal/transport/watch"
)

// bufferSize mirrors the publisher's per-subscriber buffer.
const bufferSize = 100

// drainRevisions reads ch until it is closed and returns the revision of every
// event received, in order.
func drainRevisions[T any](t *testing.T, ch <-chan T, revisionsOf func(T) []int64) []int64 {
	t.Helper()

	var got []int64

	for value := range ch {
		got = append(got, revisionsOf(value)...)
	}

	return got
}

func TestPublisher_SubscriberThatFallsBehindIsEnded(t *testing.T) {
	t.Parallel()

	type subscribe func(t *testing.T, p *watchadapter.Publisher, ns string) (func() []int64, func(), func() error)

	events := func(t *testing.T, p *watchadapter.Publisher, ns string) (func() []int64, func(), func() error) {
		t.Helper()

		ch, cleanup, err := p.Subscribe(t.Context(), "", ns)

		return func() []int64 {
			return drainRevisions(t, ch, func(ev domain.WatchEvent) []int64 { return []int64{ev.Revision} })
		}, cleanup, err
	}

	batches := func(t *testing.T, p *watchadapter.Publisher, ns string) (func() []int64, func(), func() error) {
		t.Helper()

		ch, cleanup, err := p.SubscribeBatches(t.Context(), "", ns)

		return func() []int64 {
			return drainRevisions(t, ch, func(batch []domain.WatchEvent) []int64 {
				revs := make([]int64, 0, len(batch))
				for _, ev := range batch {
					revs = append(revs, ev.Revision)
				}

				return revs
			})
		}, cleanup, err
	}

	tests := []struct {
		name      string
		subscribe subscribe
	}{
		{name: "event subscriber", subscribe: events},
		{name: "batch subscriber", subscribe: batches},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := watchadapter.NewPublisher()

			drainSlow, cleanupSlow, errSlow := tt.subscribe(t, p, "slow")
			defer cleanupSlow()

			// Another namespace's subscriber gets nothing and must stay open.
			_, cleanupOther, errOther := tt.subscribe(t, p, "other")
			defer cleanupOther()

			for rev := int64(1); rev <= bufferSize+5; rev++ {
				p.NotifyBatch(t.Context(), []domain.WatchEvent{batchEvent(rev, "slow", "/k")})
			}

			want := make([]int64, bufferSize)
			for i := range want {
				want[i] = int64(i + 1)
			}

			assert.Equal(t, want, drainSlow(), "everything before the overflow, in order, then the close")
			require.ErrorIs(t, errSlow(), domain.ErrWatchLagged)
			require.NoError(t, errOther())

			// The ended subscription is gone: cleanup after the publisher closed
			// it must not close it twice.
			assert.NotPanics(t, cleanupSlow)
		})
	}
}

func TestPublisher_SubscriptionClosedByCleanupIsNotLagged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		close func(t *testing.T, p *watchadapter.Publisher, cleanup func())
	}{
		{
			name:  "cleanup",
			close: func(_ *testing.T, _ *watchadapter.Publisher, cleanup func()) { cleanup() },
		},
		{
			name: "shutdown",
			close: func(t *testing.T, p *watchadapter.Publisher, _ func()) {
				t.Helper()
				require.NoError(t, p.Shutdown(t.Context()))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := watchadapter.NewPublisher()
			ch, cleanup, err := p.SubscribeBatches(t.Context(), "", "")

			tt.close(t, p, cleanup)

			_, open := <-ch
			assert.False(t, open)
			require.NoError(t, err())
		})
	}
}
