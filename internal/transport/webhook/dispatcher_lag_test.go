package webhook_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	webhookadapter "github.com/sergeyslonimsky/elara/internal/transport/webhook"
	webhookmock "github.com/sergeyslonimsky/elara/internal/transport/webhook/mocks"
)

func TestDispatcher_SubscriptionEnded(t *testing.T) {
	t.Parallel()

	webhooks := []*domain.Webhook{
		{ID: "on", Enabled: true},
		{ID: "off", Enabled: false},
	}

	tests := []struct {
		name string
		// err is what the ended subscription reports.
		err error
		// listErr fails listing the webhooks to record the gap in.
		listErr error
		// wantResubscribe says Run subscribes again rather than returning.
		wantResubscribe bool
		wantGapIn       []string
	}{
		{
			name:            "fell behind: gap recorded in enabled hooks, subscribed again",
			err:             domain.ErrWatchLagged,
			wantResubscribe: true,
			wantGapIn:       []string{"on"},
		},
		{
			name:            "fell behind, hooks unlistable: still subscribed again",
			err:             domain.ErrWatchLagged,
			listErr:         errors.New("store down"),
			wantResubscribe: true,
		},
		{
			name: "closed by the publisher's shutdown: Run returns",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			pub := webhookmock.NewMockeventPublisher(ctrl)
			lister := webhookmock.NewMockwebhookLister(ctrl)

			ended := make(chan domain.WatchEvent)
			close(ended)

			var endedRecv <-chan domain.WatchEvent = ended

			endedErr := tt.err
			pub.EXPECT().Subscribe(gomock.Any(), "", "").
				Return(endedRecv, func() {}, func() error { return endedErr })

			resubscribed := make(chan struct{})

			if tt.wantResubscribe {
				lister.EXPECT().List(gomock.Any()).Return(webhooks, tt.listErr)

				live := make(chan domain.WatchEvent)
				pub.EXPECT().Subscribe(gomock.Any(), "", "").
					DoAndReturn(func(context.Context, string, string) (<-chan domain.WatchEvent, func(), func() error) {
						close(resubscribed)

						return live, func() {}, func() error { return nil }
					})
			}

			dispatcher := webhookadapter.NewDispatcher(lister, pub)

			done := make(chan struct{})
			go func() {
				defer close(done)
				assert.NoError(t, dispatcher.Run(t.Context()))
			}()

			if tt.wantResubscribe {
				select {
				case <-resubscribed:
				case <-time.After(2 * time.Second):
					require.FailNow(t, "the dispatcher did not subscribe again")
				}

				require.NoError(t, dispatcher.Shutdown(t.Context()))
			}

			select {
			case <-done:
			case <-time.After(2 * time.Second):
				require.FailNow(t, "Run did not return")
			}

			for _, wh := range webhooks {
				history := dispatcher.GetDeliveryHistory(wh.ID)

				if !slices.Contains(tt.wantGapIn, wh.ID) {
					assert.Empty(t, history, wh.ID)

					continue
				}

				require.Len(t, history, 1, wh.ID)
				assert.False(t, history[0].Success)
				assert.Contains(t, history[0].Error, "events missed")
			}
		})
	}
}
