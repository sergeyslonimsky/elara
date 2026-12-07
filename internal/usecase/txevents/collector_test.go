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
