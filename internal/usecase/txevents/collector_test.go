package txevents_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/txevents"
)

// recorder logs every publish and plain notification in the order they run.
type recorder struct {
	log []string
}

func (r *recorder) publish(_ context.Context, events []domain.WatchEvent) {
	paths := make([]string, 0, len(events))
	for _, ev := range events {
		paths = append(paths, ev.Path)
	}

	r.log = append(r.log, "batch["+strings.Join(paths, ",")+"]")
}

func (r *recorder) note(name string) func(context.Context) {
	return func(context.Context) { r.log = append(r.log, name) }
}

func watchEvent(path string) domain.WatchEvent {
	return domain.NewDeleteWatchEvent(path, "ns", 7)
}

func TestCollector_AddWatchEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		collect func(c *txevents.Collector, r *recorder)
		want    []string
	}{
		{
			name: "events of several calls reach publish once, in order",
			collect: func(c *txevents.Collector, r *recorder) {
				c.AddWatchEvent(r.publish, watchEvent("/a"))
				c.AddWatchEvent(r.publish, watchEvent("/b"))
				c.AddWatchEvent(r.publish, watchEvent("/c"))
			},
			want: []string{"batch[/a,/b,/c]"},
		},
		{
			name: "the batch flushes where its first event was added",
			collect: func(c *txevents.Collector, r *recorder) {
				c.Add(r.note("before"))
				c.AddWatchEvent(r.publish, watchEvent("/a"))
				c.Add(r.note("between"))
				c.AddWatchEvent(r.publish, watchEvent("/b"))
				c.Add(r.note("after"))
			},
			want: []string{"before", "batch[/a,/b]", "between", "after"},
		},
		{
			name:    "nothing added publishes nothing",
			collect: func(*txevents.Collector, *recorder) {},
			want:    nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, c, installed := txevents.Install(t.Context())
			require.True(t, installed)

			r := &recorder{}
			tt.collect(c, r)

			assert.Empty(t, r.log, "nothing is published before the flush")

			c.Flush(t.Context())
			assert.Equal(t, tt.want, r.log)

			c.Flush(t.Context())
			assert.Equal(t, tt.want, r.log, "a second flush publishes nothing again")
		})
	}
}

func TestCollector_AddWatchEvent_NewBatchAfterFlush(t *testing.T) {
	t.Parallel()

	_, c, _ := txevents.Install(t.Context())
	r := &recorder{}

	c.AddWatchEvent(r.publish, watchEvent("/a"))
	c.Flush(t.Context())

	c.AddWatchEvent(r.publish, watchEvent("/b"))
	c.Flush(t.Context())

	assert.Equal(t, []string{"batch[/a]", "batch[/b]"}, r.log,
		"a flushed batch is not carried into the next one")
}

func TestCollector_AddWatchEvent_PrevKV(t *testing.T) {
	t.Parallel()

	kv := func(path, value string, modRev int64) *domain.KVPair {
		return &domain.KVPair{
			Namespace:      "ns",
			Path:           path,
			Value:          []byte(value),
			CreateRevision: 1,
			ModRevision:    modRev,
			Version:        modRev,
		}
	}
	put := func(typ domain.EventType, path string, rev int64, prev *domain.KVPair) domain.WatchEvent {
		ev := domain.NewConfigWatchEvent(typ, &domain.Config{Path: path, Namespace: "ns", Revision: rev})
		ev.PrevKV = prev

		return ev
	}
	del := func(path string, rev int64, prev *domain.KVPair) domain.WatchEvent {
		ev := domain.NewDeleteWatchEvent(path, "ns", rev)
		ev.PrevKV = prev

		return ev
	}

	tests := []struct {
		name string
		// batches are flushed one after another; each is one transaction.
		batches [][]domain.WatchEvent
		want    [][]*domain.KVPair
	}{
		{
			name: "a key put twice reports its state before the transaction on both events",
			batches: [][]domain.WatchEvent{{
				put(domain.EventTypeUpdated, "/a", 5, kv("/a", "v0", 4)),
				put(domain.EventTypeUpdated, "/a", 5, kv("/a", "v1", 5)),
			}},
			want: [][]*domain.KVPair{{kv("/a", "v0", 4), kv("/a", "v0", 4)}},
		},
		{
			name: "a key created then updated reports no previous state on the update",
			batches: [][]domain.WatchEvent{{
				put(domain.EventTypeCreated, "/a", 5, nil),
				put(domain.EventTypeUpdated, "/a", 5, kv("/a", "v1", 5)),
			}},
			want: [][]*domain.KVPair{{nil, nil}},
		},
		{
			name: "a key deleted then created keeps the create without a previous state",
			batches: [][]domain.WatchEvent{{
				del("/a", 5, kv("/a", "v0", 4)),
				put(domain.EventTypeCreated, "/a", 5, nil),
			}},
			want: [][]*domain.KVPair{{kv("/a", "v0", 4), nil}},
		},
		{
			name: "distinct keys keep their own previous state",
			batches: [][]domain.WatchEvent{{
				put(domain.EventTypeUpdated, "/a", 5, kv("/a", "a0", 4)),
				put(domain.EventTypeUpdated, "/b", 5, kv("/b", "b0", 3)),
				del("/c", 5, kv("/c", "c0", 2)),
			}},
			want: [][]*domain.KVPair{{kv("/a", "a0", 4), kv("/b", "b0", 3), kv("/c", "c0", 2)}},
		},
		{
			name: "the same path in another namespace is a distinct key",
			batches: [][]domain.WatchEvent{{
				put(domain.EventTypeUpdated, "/a", 5, kv("/a", "v0", 4)),
				func() domain.WatchEvent {
					ev := domain.NewConfigWatchEvent(domain.EventTypeUpdated,
						&domain.Config{Path: "/a", Namespace: "other", Revision: 5})
					ev.PrevKV = &domain.KVPair{Namespace: "other", Path: "/a", Value: []byte("o0")}

					return ev
				}(),
			}},
			want: [][]*domain.KVPair{{
				kv("/a", "v0", 4),
				{Namespace: "other", Path: "/a", Value: []byte("o0")},
			}},
		},
		{
			name: "a new batch after a flush starts from the storage-reported state",
			batches: [][]domain.WatchEvent{
				{put(domain.EventTypeUpdated, "/a", 5, kv("/a", "v0", 4))},
				{put(domain.EventTypeUpdated, "/a", 6, kv("/a", "v1", 5))},
			},
			want: [][]*domain.KVPair{{kv("/a", "v0", 4)}, {kv("/a", "v1", 5)}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, c, installed := txevents.Install(t.Context())
			require.True(t, installed)

			var got [][]*domain.KVPair

			publish := func(_ context.Context, events []domain.WatchEvent) {
				prev := make([]*domain.KVPair, 0, len(events))
				for _, ev := range events {
					prev = append(prev, ev.PrevKV)
				}

				got = append(got, prev)
			}

			for _, batch := range tt.batches {
				for _, ev := range batch {
					c.AddWatchEvent(publish, ev)
				}

				c.Flush(t.Context())
			}

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCollector_AddWatchEvent_NestedInstallSharesBatch(t *testing.T) {
	t.Parallel()

	ctx, outer, installed := txevents.Install(t.Context())
	require.True(t, installed)

	_, inner, installed := txevents.Install(ctx)
	require.False(t, installed, "a nested boundary reuses the outer collector")

	r := &recorder{}
	outer.AddWatchEvent(r.publish, watchEvent("/a"))
	inner.AddWatchEvent(r.publish, watchEvent("/b"))

	outer.Flush(t.Context())
	assert.Equal(t, []string{"batch[/a,/b]"}, r.log)
}
