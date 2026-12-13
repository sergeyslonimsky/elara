package authretention_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/storage"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/authretention"
	authretention_mock "github.com/sergeyslonimsky/elara/internal/usecase/authretention/mocks"
)

func TestPurger_Run(t *testing.T) {
	t.Parallel()

	t.Run("both retentions zero return at once", func(t *testing.T) {
		t.Parallel()

		// No expectations: a disabled purger must not touch the store at all.
		ctrl := gomock.NewController(t)
		svc := authretention.New(
			storage_mock.NewMockManager(ctrl),
			authretention_mock.NewMockpurger(ctrl),
			authretention_mock.NewMockpurger(ctrl),
			authretention_mock.NewMockpurger(ctrl),
		)
		purger := authretention.NewPurger(svc, authretention.Config{Interval: time.Millisecond, Batch: 8})

		require.NoError(t, purger.Run(t.Context()))
	})

	t.Run("purges on every tick until the context is cancelled", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		txm := storage_mock.NewMockManager(ctrl)
		sessions := authretention_mock.NewMockpurger(ctrl)
		sessionEvents := authretention_mock.NewMockpurger(ctrl)
		patEvents := authretention_mock.NewMockpurger(ctrl)
		passes := make(chan struct{}, 16)

		txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
			func(ctx context.Context, fn func(context.Context) error) error {
				return fn(ctx)
			},
		)
		// The batch size reaches the store as configured.
		sessions.EXPECT().
			PurgeBefore(gomock.Any(), gomock.AssignableToTypeOf(time.Time{}), "", 7).
			AnyTimes().
			Return(storage.PurgeBatch{}, nil)
		sessionEvents.EXPECT().
			PurgeBefore(gomock.Any(), gomock.AssignableToTypeOf(time.Time{}), "", 7).
			AnyTimes().
			Return(storage.PurgeBatch{}, nil)
		patEvents.EXPECT().
			PurgeBefore(gomock.Any(), gomock.AssignableToTypeOf(time.Time{}), "", 7).
			AnyTimes().
			DoAndReturn(func(context.Context, time.Time, string, int) (storage.PurgeBatch, error) {
				signal(passes)

				return storage.PurgeBatch{}, nil
			})

		purger := authretention.NewPurger(
			authretention.New(txm, sessions, sessionEvents, patEvents),
			authretention.Config{
				SessionGrace:   time.Hour,
				EventRetention: time.Hour,
				Interval:       time.Millisecond,
				Batch:          7,
			},
		)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)

		go func() { done <- purger.Run(ctx) }()

		waitSignals(t, passes, 2)
		cancel()
		requireStopped(t, done)
	})

	t.Run("a failing pass does not stop the loop", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		txm := storage_mock.NewMockManager(ctrl)
		passes := make(chan struct{}, 16)

		txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
			func(context.Context, func(context.Context) error) error {
				signal(passes)

				return errors.New("store unavailable")
			},
		)

		purger := authretention.NewPurger(
			authretention.New(
				txm,
				authretention_mock.NewMockpurger(ctrl),
				authretention_mock.NewMockpurger(ctrl),
				authretention_mock.NewMockpurger(ctrl),
			),
			authretention.Config{SessionGrace: time.Hour, Interval: time.Millisecond, Batch: 7},
		)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)

		go func() { done <- purger.Run(ctx) }()

		waitSignals(t, passes, 3)
		cancel()
		requireStopped(t, done)
	})
}

func TestNewPurger_RejectsUnusableSettings(t *testing.T) {
	t.Parallel()

	// time.NewTicker panics on a non-positive interval: a zero interval must
	// fall back to a usable one instead of killing the worker on start.
	ctrl := gomock.NewController(t)
	svc := authretention.New(
		storage_mock.NewMockManager(ctrl),
		authretention_mock.NewMockpurger(ctrl),
		authretention_mock.NewMockpurger(ctrl),
		authretention_mock.NewMockpurger(ctrl),
	)
	purger := authretention.NewPurger(svc, authretention.Config{EventRetention: time.Hour})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- purger.Run(ctx) }()

	cancel()
	requireStopped(t, done)
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func waitSignals(t *testing.T, ch chan struct{}, n int) {
	t.Helper()

	for range n {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatal("expected the purger to run a pass")
		}
	}
}

func requireStopped(t *testing.T, done chan error) {
	t.Helper()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorContains(t, err, "auth retention purger stopped")
	case <-time.After(2 * time.Second):
		t.Fatal("expected Run to return once the context was cancelled")
	}
}
