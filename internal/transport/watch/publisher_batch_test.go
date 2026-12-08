package watch_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	watchadapter "github.com/sergeyslonimsky/elara/internal/transport/watch"
)

// recvBatches collects every batch delivered within a short window.
func recvBatches(t *testing.T, ch <-chan []domain.WatchEvent) [][]domain.WatchEvent {
	t.Helper()

	var got [][]domain.WatchEvent

	for {
		select {
		case batch, ok := <-ch:
			if !ok {
				return got
			}

			got = append(got, batch)
		case <-time.After(50 * time.Millisecond):
			return got
		}
	}
}

func batchEvent(rev int64, ns, path string) domain.WatchEvent {
	return domain.WatchEvent{Type: domain.EventTypeDeleted, Path: path, Namespace: ns, Revision: rev}
}

func TestPublisher_NotifyBatch_SubscribeBatches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		events []domain.WatchEvent
		want   [][]domain.WatchEvent
	}{
		{
			name: "one revision arrives as one slice of its matching events",
			events: []domain.WatchEvent{
				batchEvent(5, "default", "/app/a"),
				batchEvent(5, "default", "/other"),
				batchEvent(5, "other", "/app/b"),
				batchEvent(5, "default", "/app/c"),
			},
			want: [][]domain.WatchEvent{{
				batchEvent(5, "default", "/app/a"),
				batchEvent(5, "default", "/app/c"),
			}},
		},
		{
			name: "mixed revisions arrive as one slice per revision run",
			events: []domain.WatchEvent{
				batchEvent(5, "default", "/app/a"),
				batchEvent(5, "default", "/app/b"),
				batchEvent(6, "default", "/app/c"),
			},
			want: [][]domain.WatchEvent{
				{batchEvent(5, "default", "/app/a"), batchEvent(5, "default", "/app/b")},
				{batchEvent(6, "default", "/app/c")},
			},
		},
		{
			name: "a revision without a matching event is skipped",
			events: []domain.WatchEvent{
				batchEvent(5, "default", "/other"),
				batchEvent(6, "default", "/app/a"),
			},
			want: [][]domain.WatchEvent{{batchEvent(6, "default", "/app/a")}},
		},
		{
			name: "nothing matching delivers nothing",
			events: []domain.WatchEvent{
				batchEvent(5, "other", "/app/a"),
				batchEvent(5, "default", "/other"),
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := watchadapter.NewPublisher()
			t.Cleanup(func() { _ = p.Shutdown(t.Context()) })

			batches, cleanup, _ := p.SubscribeBatches(t.Context(), "/app", "default")
			t.Cleanup(cleanup)

			p.NotifyBatch(t.Context(), tt.events)

			assert.Equal(t, tt.want, recvBatches(t, batches))
		})
	}
}

func TestPublisher_NotifyBatch_SubscribeGetsEventsOneByOne(t *testing.T) {
	t.Parallel()

	p := watchadapter.NewPublisher()
	t.Cleanup(func() { _ = p.Shutdown(t.Context()) })

	events, cleanup, _ := p.Subscribe(t.Context(), "/app", "default")
	t.Cleanup(cleanup)

	p.NotifyBatch(t.Context(), []domain.WatchEvent{
		batchEvent(5, "default", "/app/a"),
		batchEvent(5, "default", "/other"),
		batchEvent(5, "default", "/app/b"),
		batchEvent(5, "default", "/app/c"),
	})

	got := make([]domain.WatchEvent, 0, 3)

	for range 3 {
		ev, ok := recvEvent(t, events)
		require.True(t, ok)

		got = append(got, ev)
	}

	assert.Equal(t, []domain.WatchEvent{
		batchEvent(5, "default", "/app/a"),
		batchEvent(5, "default", "/app/b"),
		batchEvent(5, "default", "/app/c"),
	}, got, "matching events arrive individually, in order")
	assertNoEventWithin(t, events)
}

func TestPublisher_SingleNotify_ReachesBatchSubscriberAsOneElementSlice(t *testing.T) {
	t.Parallel()

	p := watchadapter.NewPublisher()
	t.Cleanup(func() { _ = p.Shutdown(t.Context()) })

	batches, cleanup, _ := p.SubscribeBatches(t.Context(), "", "default")
	t.Cleanup(cleanup)

	p.NotifyCreated(t.Context(), &domain.Config{Path: "/foo", Namespace: "default", Revision: 4})
	p.NotifyDeleted(t.Context(), "/bar", "default", 5)

	got := recvBatches(t, batches)
	require.Len(t, got, 2)
	require.Len(t, got[0], 1)
	assert.Equal(t, domain.EventTypeCreated, got[0][0].Type)
	assert.Equal(t, "/foo", got[0][0].Path)
	assert.Equal(t, int64(4), got[0][0].Revision)
	require.Len(t, got[1], 1)
	assert.Equal(t, domain.EventTypeDeleted, got[1][0].Type)
	assert.Equal(t, int64(5), got[1][0].Revision)
}

func TestPublisher_SubscribeBatches_CleanupAndShutdownClose(t *testing.T) {
	t.Parallel()

	p := watchadapter.NewPublisher()

	first, cleanup, _ := p.SubscribeBatches(t.Context(), "", "")
	cleanup()
	cleanup() // idempotent

	_, ok := <-first
	assert.False(t, ok, "cleanup closes the batch channel")

	second, cleanup2, _ := p.SubscribeBatches(t.Context(), "", "")
	t.Cleanup(cleanup2)

	require.NoError(t, p.Shutdown(t.Context()))

	_, ok = <-second
	assert.False(t, ok, "shutdown closes the batch channel")
}
