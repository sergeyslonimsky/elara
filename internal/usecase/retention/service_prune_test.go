package retention_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/retention"
	retention_mock "github.com/sergeyslonimsky/elara/internal/usecase/retention/mocks"
)

func TestService_Prune(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		retain   int64
		batch    int
		mockFunc func(*gomock.Controller) *retention.Service
		wantErr  string
		want     int64
	}{
		{
			name:   "zero retain keeps everything and touches nothing",
			retain: 0,
			batch:  10,
			mockFunc: func(_ *gomock.Controller) *retention.Service {
				return retention.New(nil, nil)
			},
			want: 0,
		},
		{
			name:   "negative retain keeps everything and touches nothing",
			retain: -3,
			batch:  10,
			mockFunc: func(_ *gomock.Controller) *retention.Service {
				return retention.New(nil, nil)
			},
			want: 0,
		},
		{
			name:   "nothing compacted and the window covers the whole history: no writes",
			retain: 5,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				hist := retention_mock.NewMockhistory(ctrl)
				hist.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 5, Compacted: 0}, nil)

				return retention.New(storage_mock.NewMockManager(ctrl), hist)
			},
			want: 0,
		},
		{
			name:   "window covers the whole history: no advance, deletion resumes up to the stored boundary",
			retain: 5,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 5, Compacted: 2}, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(2), 10).Return(true, nil),
				)

				return retention.New(txm, hist)
			},
			want: 2,
		},
		{
			// A window grown to the whole history after a crash mid-deletion
			// must still finish deleting below the stored boundary.
			name:   "window equals the history above a stored boundary: prunes up to the stored boundary",
			retain: 10,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 6}, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 10).Return(false, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 10).Return(true, nil),
				)

				return retention.New(txm, hist)
			},
			want: 6,
		},
		{
			name:   "window grown past the stored boundary: prunes up to the stored boundary, not below it",
			retain: 8,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 6}, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 10).Return(false, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 10).Return(true, nil),
				)

				return retention.New(txm, hist)
			},
			want: 6,
		},
		{
			name:   "window ends exactly at the stored boundary: no advance, deletion still runs",
			retain: 4,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 6}, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 10).Return(true, nil),
				)

				return retention.New(txm, hist)
			},
			want: 6,
		},
		{
			name:   "advances the boundary, then prunes in batches until done",
			retain: 4,
			batch:  100,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 3}, nil),
					expectTx(txm),
					hist.EXPECT().AdvanceCompactRevision(gomock.Any(), int64(6)).Return(int64(6), nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 100).Return(false, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 100).Return(false, nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 100).Return(true, nil),
				)

				return retention.New(txm, hist)
			},
			want: 6,
		},
		{
			name:   "prunes up to the stored boundary when it is already higher",
			retain: 4,
			batch:  1,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 3}, nil),
					expectTx(txm),
					hist.EXPECT().AdvanceCompactRevision(gomock.Any(), int64(6)).Return(int64(8), nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(8), 1).Return(true, nil),
				)

				return retention.New(txm, hist)
			},
			want: 8,
		},
		{
			name:   "revision bounds error",
			retain: 4,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				hist := retention_mock.NewMockhistory(ctrl)
				hist.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{}, errors.New("bounds unavailable"))

				return retention.New(storage_mock.NewMockManager(ctrl), hist)
			},
			wantErr: "prune history: bounds unavailable",
			want:    0,
		},
		{
			name:   "advance error stops before any deletion",
			retain: 4,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 3}, nil),
					expectTx(txm),
					hist.EXPECT().
						AdvanceCompactRevision(gomock.Any(), int64(6)).
						Return(int64(0), errors.New("put compact revision: disk full")),
				)

				return retention.New(txm, hist)
			},
			wantErr: "prune history: put compact revision: disk full",
			want:    0,
		},
		{
			name:   "transaction error on advance",
			retain: 4,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 3}, nil),
					txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).Return(errors.New("begin tx: closed")),
				)

				return retention.New(txm, hist)
			},
			wantErr: "prune history: begin tx: closed",
			want:    0,
		},
		{
			name:   "prune batch error keeps the advanced boundary",
			retain: 4,
			batch:  10,
			mockFunc: func(ctrl *gomock.Controller) *retention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				hist := retention_mock.NewMockhistory(ctrl)

				gomock.InOrder(
					hist.EXPECT().
						RevisionBounds(gomock.Any()).
						Return(domain.RevisionBounds{Current: 10, Compacted: 3}, nil),
					expectTx(txm),
					hist.EXPECT().AdvanceCompactRevision(gomock.Any(), int64(6)).Return(int64(6), nil),
					expectTx(txm),
					hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 10).Return(false, nil),
					expectTx(txm),
					hist.EXPECT().
						PruneHistory(gomock.Any(), int64(6), 10).
						Return(false, errors.New("delete superseded record: disk full")),
				)

				return retention.New(txm, hist)
			},
			wantErr: "prune history: delete superseded record: disk full",
			want:    6,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut := tt.mockFunc(ctrl)

			got, err := sut.Prune(t.Context(), tt.retain, tt.batch)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Equal(t, tt.want, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_Prune_StopsWhenContextCancelled(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	txm := storage_mock.NewMockManager(ctrl)
	hist := retention_mock.NewMockhistory(ctrl)

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	gomock.InOrder(
		hist.EXPECT().
			RevisionBounds(gomock.Any()).
			Return(domain.RevisionBounds{Current: 10, Compacted: 3}, nil),
		expectTx(txm),
		hist.EXPECT().AdvanceCompactRevision(gomock.Any(), int64(6)).Return(int64(6), nil),
		expectTx(txm),
		// The batch is not done, but the caller is shutting down: the next
		// batch must not start.
		hist.EXPECT().PruneHistory(gomock.Any(), int64(6), 10).DoAndReturn(
			func(context.Context, int64, int) (bool, error) {
				cancel()

				return false, nil
			},
		),
	)

	got, err := retention.New(txm, hist).Prune(ctx, 4, 10)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "prune history: context canceled")
	assert.Equal(t, int64(6), got)
}

// expectTx expects one transaction and runs its callback with the context it
// was given.
func expectTx(txm *storage_mock.MockManager) *gomock.Call {
	return txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(ctx)
		},
	)
}
