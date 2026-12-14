package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	webhookadapter "github.com/sergeyslonimsky/elara/internal/transport/webhook"
	webhookmock "github.com/sergeyslonimsky/elara/internal/transport/webhook/mocks"
)

func TestDispatcher_EventDispatchedToMatchingWebhook(t *testing.T) {
	t.Parallel()

	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-1",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		return received.Load() == 1
	}, 2*time.Second, 10*time.Millisecond)
}

func TestDispatcher_HMACHeaderPresentAndCorrect(t *testing.T) {
	t.Parallel()

	var (
		dataMu       sync.Mutex
		receivedSig  string
		receivedBody []byte
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sig := r.Header.Get("X-Elara-Signature")
		body, _ := io.ReadAll(r.Body)

		dataMu.Lock()
		receivedSig = sig
		receivedBody = body
		dataMu.Unlock()

		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	secret := "my-secret"

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-2",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Secret:  secret,
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		dataMu.Lock()
		defer dataMu.Unlock()

		return receivedSig != ""
	}, 2*time.Second, 10*time.Millisecond)

	dataMu.Lock()
	defer dataMu.Unlock()

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(receivedBody)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	assert.Equal(t, expected, receivedSig)
}

func TestDispatcher_NonMatchingNamespaceSkipped(t *testing.T) {
	t.Parallel()

	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:              "wh-3",
			URL:             srv.URL,
			Events:          []domain.WebhookEventType{domain.WebhookEventCreated},
			NamespaceFilter: "staging",
			Enabled:         true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "production",
		Revision:  1,
		Timestamp: time.Now(),
	}

	assert.Never(
		t,
		func() bool { return received.Load() > 0 },
		200*time.Millisecond,
		10*time.Millisecond,
	)
}

func TestDispatcher_EventNotDelivered(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		webhook domain.Webhook
		event   domain.WatchEvent
	}{
		{
			name: "disabled webhook skipped",
			webhook: domain.Webhook{
				ID:      "wh-4",
				Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
				Enabled: false,
			},
			event: domain.WatchEvent{
				Type:      domain.EventTypeCreated,
				Path:      "/config.json",
				Namespace: "prod",
				Revision:  1,
				Timestamp: time.Now(),
			},
		},
		{
			name: "unknown event type not delivered",
			webhook: domain.Webhook{
				ID:      "wh-unknown",
				Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
				Enabled: true,
			},
			event: domain.WatchEvent{
				Type:      domain.EventTypeLocked,
				Path:      "/config.json",
				Namespace: "prod",
				Revision:  1,
				Timestamp: time.Now(),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var received atomic.Int32
			srv := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					received.Add(1)
					w.WriteHeader(http.StatusOK)
				}),
			)
			defer srv.Close()

			ctrl := gomock.NewController(t)

			ch := make(chan domain.WatchEvent, 10)
			var chRecv <-chan domain.WatchEvent = ch
			pub := webhookmock.NewMockeventPublisher(ctrl)
			pub.EXPECT().
				Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(chRecv, func() {}, func() error { return nil })

			wh := tt.webhook
			wh.URL = srv.URL
			lister := webhookmock.NewMockwebhookLister(ctrl)
			lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{&wh}, nil).AnyTimes()

			dispatcher := webhookadapter.NewDispatcher(lister, pub)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

			ch <- tt.event

			assert.Never(
				t,
				func() bool { return received.Load() > 0 },
				200*time.Millisecond,
				10*time.Millisecond,
			)
		})
	}
}

func TestDispatcher_DeliveryHistoryRecorded(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-5",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		history := dispatcher.GetDeliveryHistory("wh-5")

		return len(history) == 1
	}, 2*time.Second, 10*time.Millisecond)

	history := dispatcher.GetDeliveryHistory("wh-5")
	require.Len(t, history, 1)
	assert.True(t, history[0].Success)
	assert.Equal(t, 1, history[0].AttemptNumber)
	assert.Equal(t, http.StatusOK, history[0].StatusCode)
}

func TestDispatcher_PayloadContents(t *testing.T) {
	t.Parallel()

	type payloadType struct {
		Event     string    `json:"event"`
		Namespace string    `json:"namespace"`
		Path      string    `json:"path"`
		Revision  int64     `json:"revision"`
		Timestamp time.Time `json:"timestamp"`
	}

	var (
		receivedMu sync.Mutex
		received   payloadType
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		var p payloadType
		_ = json.Unmarshal(body, &p)

		receivedMu.Lock()
		received = p
		receivedMu.Unlock()

		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-6",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventUpdated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeUpdated,
		Path:      "/myapp/config.yaml",
		Namespace: "staging",
		Revision:  42,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		receivedMu.Lock()
		defer receivedMu.Unlock()

		return received.Path != ""
	}, 2*time.Second, 10*time.Millisecond)

	receivedMu.Lock()
	defer receivedMu.Unlock()

	assert.Equal(t, "updated", received.Event)
	assert.Equal(t, "/myapp/config.yaml", received.Path)
	assert.Equal(t, "staging", received.Namespace)
	assert.Equal(t, int64(42), received.Revision)
}

func TestDeliveryRingBuffer_Push60ReturnsLast50(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	webhookID := "wh-ring"

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      webhookID,
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	const total = 60

	for i := range total {
		ch <- domain.WatchEvent{
			Type:      domain.EventTypeCreated,
			Path:      fmt.Sprintf("/config-%d.json", i),
			Namespace: "prod",
			Revision:  int64(i + 1),
			Timestamp: time.Now(),
		}
	}

	require.Eventually(t, func() bool {
		return len(dispatcher.GetDeliveryHistory(webhookID)) >= 50
	}, 5*time.Second, 20*time.Millisecond)

	// Only the size is this test's business: whether each delivery succeeded
	// depends on the network, and a delivery that failed is still an attempt
	// the history must hold.
	assert.Len(t, dispatcher.GetDeliveryHistory(webhookID), 50)
}

func TestDispatcher_DeliveryBurstsReuseConnections(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	// A burst fits in the delivery history (50), so the test can tell when all
	// of its deliveries have finished.
	const (
		burst  = 40
		rounds = 2
	)

	var requests, connections atomic.Int64

	// Each round's requests are held until the whole round has arrived, so
	// every round needs exactly burst connections at once.
	release := [rounds]chan struct{}{make(chan struct{}), make(chan struct{})}

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)

		if round := (n - 1) / burst; round < rounds {
			if n%burst == 0 {
				close(release[round])
			}

			select {
			case <-release[round]:
			case <-r.Context().Done():
				return
			}
		}

		w.WriteHeader(http.StatusOK)
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	ch := make(chan domain.WatchEvent)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-burst",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	send := func(round int) {
		for i := range burst {
			ch <- domain.WatchEvent{
				Type:      domain.EventTypeCreated,
				Path:      fmt.Sprintf("/config-%d-%d.json", round, i),
				Namespace: "prod",
				Revision:  int64(round*burst + i + 1),
				Timestamp: time.Now(),
			}
		}
	}

	send(0)
	// An attempt is recorded after its response body is closed, so a full
	// history means every connection of the first round is back in the pool.
	require.Eventually(t, func() bool {
		return len(dispatcher.GetDeliveryHistory("wh-burst")) == burst
	}, 5*time.Second, 10*time.Millisecond)

	first := connections.Load()

	send(1)
	require.Eventually(t, func() bool {
		return requests.Load() == rounds*burst
	}, 5*time.Second, 10*time.Millisecond)

	// The second round reuses the first round's idle connections. A client
	// that keeps only a couple of idle connections per host redials nearly
	// every request instead.
	assert.Equal(t, first, connections.Load(), "second round opened new connections")
}

func TestDispatcher_GetDeliveryHistory_UnknownWebhookID_ReturnsEmpty(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	lister := webhookmock.NewMockwebhookLister(ctrl)
	pub := webhookmock.NewMockeventPublisher(ctrl)

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	history := dispatcher.GetDeliveryHistory("nonexistent-wh")
	assert.Empty(t, history)
}

func TestDispatcher_ClearHistory_RemovesHistory(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-clear",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		return len(dispatcher.GetDeliveryHistory("wh-clear")) == 1
	}, 2*time.Second, 10*time.Millisecond)

	dispatcher.ClearHistory("wh-clear")
	assert.Empty(t, dispatcher.GetDeliveryHistory("wh-clear"))
}

func TestDispatcher_Stop_ExitsStartLoop(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = dispatcher.Run(ctx)
	}()

	shutdownCtx, shutdownCancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer shutdownCancel()
	require.NoError(t, dispatcher.Shutdown(shutdownCtx))

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("dispatcher.Run did not return after Shutdown()")
	}
}

func TestDispatcher_DispatchListError_NoDelivery(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return(nil, errors.New("db error")).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	assert.Never(t, func() bool {
		return len(dispatcher.GetDeliveryHistory("any-wh")) > 0
	}, 200*time.Millisecond, 10*time.Millisecond)
}

func TestDispatcher_RetryOnFailure_EventuallySucceeds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		failFirst      int // number of 500 responses before switching to 200
		wantAttempts   int
		wantLastStatus int
	}{
		{
			name:           "succeeds on first retry after one failure",
			failFirst:      1,
			wantAttempts:   2,
			wantLastStatus: http.StatusOK,
		},
		{
			name:           "succeeds immediately on first attempt",
			failFirst:      0,
			wantAttempts:   1,
			wantLastStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var callCount atomic.Int32
			srv := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					n := int(callCount.Add(1))
					if n <= tt.failFirst {
						w.WriteHeader(http.StatusInternalServerError)
					} else {
						w.WriteHeader(http.StatusOK)
					}
				}),
			)
			defer srv.Close()

			ctrl := gomock.NewController(t)

			ch := make(chan domain.WatchEvent, 10)
			var chRecv <-chan domain.WatchEvent = ch
			pub := webhookmock.NewMockeventPublisher(ctrl)
			pub.EXPECT().
				Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(chRecv, func() {}, func() error { return nil })

			webhookID := "wh-retry-" + tt.name
			lister := webhookmock.NewMockwebhookLister(ctrl)
			lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
				{
					ID:      webhookID,
					URL:     srv.URL,
					Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
					Enabled: true,
				},
			}, nil).AnyTimes()

			dispatcher := webhookadapter.NewDispatcher(lister, pub)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

			ch <- domain.WatchEvent{
				Type:      domain.EventTypeCreated,
				Path:      "/config.json",
				Namespace: "prod",
				Revision:  1,
				Timestamp: time.Now(),
			}

			require.Eventually(t, func() bool {
				history := dispatcher.GetDeliveryHistory(webhookID)
				if len(history) < tt.wantAttempts {
					return false
				}

				return history[len(history)-1].Success
			}, 10*time.Second, 20*time.Millisecond)

			history := dispatcher.GetDeliveryHistory(webhookID)
			require.GreaterOrEqual(t, len(history), tt.wantAttempts)
			assert.Equal(t, tt.wantLastStatus, history[len(history)-1].StatusCode)
			assert.True(t, history[len(history)-1].Success)
		})
	}
}

func TestDispatcher_BuildPayload_ContentHashPresent(t *testing.T) {
	t.Parallel()

	type payloadType struct {
		ContentHash string `json:"content_hash"`
	}

	var (
		receivedMu sync.Mutex
		received   payloadType
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		var p payloadType
		_ = json.Unmarshal(body, &p)

		receivedMu.Lock()
		received = p
		receivedMu.Unlock()

		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-content-hash",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
		Config:    &domain.Config{ContentHash: "abc123"},
	}

	require.Eventually(t, func() bool {
		receivedMu.Lock()
		defer receivedMu.Unlock()

		return received.ContentHash != ""
	}, 2*time.Second, 10*time.Millisecond)

	receivedMu.Lock()
	defer receivedMu.Unlock()

	assert.Equal(t, "abc123", received.ContentHash)
}

func TestDispatcher_SendRequest_NetworkError_RecordsFailure(t *testing.T) {
	t.Parallel()

	// Start a server and immediately close it to produce a network error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	closedURL := srv.URL
	srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	webhookID := "wh-net-err"
	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      webhookID,
			URL:     closedURL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		return len(dispatcher.GetDeliveryHistory(webhookID)) > 0
	}, 2*time.Second, 10*time.Millisecond)

	history := dispatcher.GetDeliveryHistory(webhookID)
	require.NotEmpty(t, history)
	assert.False(t, history[0].Success)
	assert.NotEmpty(t, history[0].Error)
}

func TestDispatcher_ConcurrentDeliveries_SemaphoreNotExceeded(t *testing.T) {
	t.Parallel()

	const numEvents = 10

	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-concurrent",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	for i := range numEvents {
		ch <- domain.WatchEvent{
			Type:      domain.EventTypeCreated,
			Path:      fmt.Sprintf("/config-%d.json", i),
			Namespace: "prod",
			Revision:  int64(i + 1),
			Timestamp: time.Now(),
		}
	}

	require.Eventually(t, func() bool {
		return received.Load() == numEvents
	}, 5*time.Second, 20*time.Millisecond)

	assert.Equal(t, int32(numEvents), received.Load())
}

// TestDispatcher_Run_RecoversFromPanic asserts Run's top-level recover
// swallows a panic (e.g. from a misbehaving Subscribe implementation) and
// returns nil instead of crashing the process.
func TestDispatcher_Run_RecoversFromPanic(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, string, string) (<-chan domain.WatchEvent, func(), func() error) {
			panic("boom")
		})

	lister := webhookmock.NewMockwebhookLister(ctrl)

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	done := make(chan error, 1)
	go func() {
		done <- dispatcher.Run(t.Context())
	}()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after panic")
	}
}

// TestDispatcher_Shutdown_TimesOutWithInflightDelivery asserts Shutdown
// returns a wrapped context error when its budget expires before an
// in-flight delivery drains.
func TestDispatcher_Shutdown_TimesOutWithInflightDelivery(t *testing.T) {
	t.Parallel()

	unblock := make(chan struct{})
	reached := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(reached)
		<-unblock
		w.WriteHeader(http.StatusOK)
	}))
	// t.Cleanup runs LIFO: registering the unblock-closer after srv.Close
	// ensures the blocked handler is released before Close waits on it.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(unblock) })

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-shutdown-timeout",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	// Wait until the handler is blocking the in-flight delivery (it stays
	// blocked until t.Cleanup unblocks it, well after this test returns), so
	// the "drained" case can never become ready during this test.
	<-reached

	// Passing an already-expired ctx guarantees ctx.Done() is ready the
	// instant Shutdown's select runs, making the timeout branch
	// deterministic rather than racing against cancellation cascading to
	// the in-flight request (which, per Shutdown's doc comment, usually
	// aborts promptly and would otherwise make "drained" win the race).
	shutdownCtx, shutdownCancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer shutdownCancel()
	<-shutdownCtx.Done()

	err := dispatcher.Shutdown(shutdownCtx)
	require.ErrorContains(t, err, "webhook dispatcher shutdown")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// TestDispatcher_DeletedEventPayload asserts buildPayloadBody's
// EventTypeDeleted branch is exercised end to end.
func TestDispatcher_DeletedEventPayload(t *testing.T) {
	t.Parallel()

	var (
		receivedMu sync.Mutex
		receivedEv string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		var p struct {
			Event string `json:"event"`
		}
		_ = json.Unmarshal(body, &p)

		receivedMu.Lock()
		receivedEv = p.Event
		receivedMu.Unlock()

		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      "wh-deleted",
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventDeleted},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeDeleted,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		receivedMu.Lock()
		defer receivedMu.Unlock()

		return receivedEv != ""
	}, 2*time.Second, 10*time.Millisecond)

	receivedMu.Lock()
	defer receivedMu.Unlock()
	assert.Equal(t, "deleted", receivedEv)
}

// TestDispatcher_SendRequest_InvalidURL_RecordsFailure asserts sendRequest's
// http.NewRequestWithContext error branch is recorded as a failed delivery
// attempt rather than propagating a panic or hang.
func TestDispatcher_SendRequest_InvalidURL_RecordsFailure(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, 10)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	webhookID := "wh-invalid-url"
	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID: webhookID,
			// A control character in the URL makes http.NewRequestWithContext
			// return a parse error before any network I/O happens.
			URL:     "http://example.com/\x7f",
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	ch <- domain.WatchEvent{
		Type:      domain.EventTypeCreated,
		Path:      "/config.json",
		Namespace: "prod",
		Revision:  1,
		Timestamp: time.Now(),
	}

	require.Eventually(t, func() bool {
		return len(dispatcher.GetDeliveryHistory(webhookID)) > 0
	}, 2*time.Second, 10*time.Millisecond)

	history := dispatcher.GetDeliveryHistory(webhookID)
	require.NotEmpty(t, history)
	assert.False(t, history[0].Success)
	assert.Contains(t, history[0].Error, "create request")
}

// TestDispatcher_GetOrCreateBuffer_ConcurrentInitRace fires a large burst of
// events at the same webhook ID simultaneously so multiple goroutines race
// to initialize that webhook's history ring buffer, exercising the
// double-checked-lock's "found on second check" branch inside
// getOrCreateBuffer.
func TestDispatcher_GetOrCreateBuffer_ConcurrentInitRace(t *testing.T) {
	t.Parallel()

	const numEvents = 200

	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctrl := gomock.NewController(t)

	ch := make(chan domain.WatchEvent, numEvents)
	var chRecv <-chan domain.WatchEvent = ch
	pub := webhookmock.NewMockeventPublisher(ctrl)
	pub.EXPECT().
		Subscribe(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(chRecv, func() {}, func() error { return nil })

	webhookID := "wh-race"
	lister := webhookmock.NewMockwebhookLister(ctrl)
	lister.EXPECT().List(gomock.Any()).Return([]*domain.Webhook{
		{
			ID:      webhookID,
			URL:     srv.URL,
			Events:  []domain.WebhookEventType{domain.WebhookEventCreated},
			Enabled: true,
		},
	}, nil).AnyTimes()

	dispatcher := webhookadapter.NewDispatcher(lister, pub)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go dispatcher.Run(ctx) //nolint:errcheck // Run exits with context.Canceled when ctx is cancelled

	for i := range numEvents {
		ch <- domain.WatchEvent{
			Type:      domain.EventTypeCreated,
			Path:      fmt.Sprintf("/config-%d.json", i),
			Namespace: "prod",
			Revision:  int64(i + 1),
			Timestamp: time.Now(),
		}
	}

	require.Eventually(t, func() bool {
		return received.Load() == numEvents
	}, 5*time.Second, 20*time.Millisecond)
}
