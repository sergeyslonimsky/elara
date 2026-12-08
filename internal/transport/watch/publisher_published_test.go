package watch_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/transport/watch"
)

func TestPublisher_PublishedRevision(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		publish func(p *watch.Publisher)
		want    int64
	}{
		{
			name:    "nothing published",
			publish: func(*watch.Publisher) {},
			want:    0,
		},
		{
			name: "the highest revision of a batch",
			publish: func(p *watch.Publisher) {
				p.NotifyBatch(t.Context(), []domain.WatchEvent{
					domain.NewDeleteWatchEvent("/a", "prod", 4),
					domain.NewDeleteWatchEvent("/b", "prod", 4),
				})
				p.NotifyDeleted(t.Context(), "/c", "prod", 6)
			},
			want: 6,
		},
		{
			name: "an event without a revision does not move it back",
			publish: func(p *watch.Publisher) {
				p.NotifyDeleted(t.Context(), "/c", "prod", 6)
				p.NotifyNamespaceLocked(t.Context(), "prod")
			},
			want: 6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := watch.NewPublisher()
			tt.publish(p)

			assert.Equal(t, tt.want, p.PublishedRevision())
		})
	}
}
