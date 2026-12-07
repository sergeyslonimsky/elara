package retention_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/retention"
	retention_mock "github.com/sergeyslonimsky/elara/internal/usecase/retention/mocks"
)

func TestPruner_Run(t *testing.T) {
	t.Parallel()

	t.Run("zero retain returns at once", func(t *testing.T) {
		t.Parallel()

		// No mocks: a disabled pruner must not read the store at all.
		ctrl := gomock.NewController(t)
		svc := retention.New(storage_mock.NewMockManager(ctrl), retention_mock.NewMockhistory(ctrl))
		pruner := retention.NewPruner(svc, 0, time.Millisecond, 8)

		require.NoError(t, pruner.Run(t.Context()))
	})

	t.Run("prunes on every tick until the context is cancelled", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		txm := storage_mock.NewMockManager(ctrl)
		hist := retention_mock.NewMockhistory(ctrl)
		pruned := make(chan struct{}, 16)

		txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
			func(ctx context.Context, fn func(context.Context) error) error {
				return fn(ctx)
			},
		)
		hist.EXPECT().
			RevisionBounds(gomock.Any()).
			AnyTimes().
			Return(domain.RevisionBounds{Current: 10}, nil)
		hist.EXPECT().AdvanceCompactRevision(gomock.Any(), int64(8)).AnyTimes().Return(int64(8), nil)
		// The batch size reaches the store as configured.
		hist.EXPECT().PruneHistory(gomock.Any(), int64(8), 7).AnyTimes().DoAndReturn(
			func(context.Context, int64, int) (bool, error) {
				signal(pruned)

				return true, nil
			},
		)

		pruner := retention.NewPruner(retention.New(txm, hist), 2, time.Millisecond, 7)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)

		go func() { done <- pruner.Run(ctx) }()

		waitSignals(t, pruned, 2)
		cancel()
		requireStopped(t, done)
	})

	t.Run("a failing pass does not stop the loop", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		hist := retention_mock.NewMockhistory(ctrl)
		passes := make(chan struct{}, 16)

		hist.EXPECT().RevisionBounds(gomock.Any()).AnyTimes().DoAndReturn(
			func(context.Context) (domain.RevisionBounds, error) {
				signal(passes)

				return domain.RevisionBounds{}, errors.New("store unavailable")
			},
		)

		pruner := retention.NewPruner(retention.New(storage_mock.NewMockManager(ctrl), hist), 2, time.Millisecond, 7)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)

		go func() { done <- pruner.Run(ctx) }()

		waitSignals(t, passes, 3)
		cancel()
		requireStopped(t, done)
	})
}

func TestNewPruner_RejectsUnusableSettings(t *testing.T) {
	t.Parallel()

	// time.NewTicker panics on a non-positive interval: a zero interval must
	// fall back to a usable one instead of killing the worker on start.
	ctrl := gomock.NewController(t)
	svc := retention.New(storage_mock.NewMockManager(ctrl), retention_mock.NewMockhistory(ctrl))
	pruner := retention.NewPruner(svc, 2, 0, 0)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- pruner.Run(ctx) }()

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
			t.Fatal("expected the pruner to run a pass")
		}
	}
}

func requireStopped(t *testing.T, done chan error) {
	t.Helper()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorContains(t, err, "history pruner stopped")
	case <-time.After(2 * time.Second):
		t.Fatal("expected Run to return once the context was cancelled")
	}
}
