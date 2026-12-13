package authretention_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/storage"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/authretention"
	authretention_mock "github.com/sergeyslonimsky/elara/internal/usecase/authretention/mocks"
)

func TestService_Purge(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	sessionCutoff := now.Add(-time.Hour)
	eventCutoff := now.Add(-24 * time.Hour)
	errDB := errors.New("db down")
	errTx := errors.New("tx refused")

	both := authretention.PurgeInput{
		Now:            now,
		SessionGrace:   time.Hour,
		EventRetention: 24 * time.Hour,
		Batch:          5,
	}

	tests := []struct {
		name     string
		input    authretention.PurgeInput
		mockFunc func(*gomock.Controller) *authretention.Service
		errIs    error
		wantErr  string
		// want holds the counts also on error: a pass cut short reports what
		// it deleted before it stopped.
		want authretention.PurgeResult
	}{
		{
			name:  "both retentions zero touch nothing",
			input: authretention.PurgeInput{Now: now, Batch: 5},
			mockFunc: func(_ *gomock.Controller) *authretention.Service {
				return authretention.New(nil, nil, nil, nil)
			},
		},
		{
			name:  "both retentions negative touch nothing",
			input: authretention.PurgeInput{Now: now, SessionGrace: -time.Hour, EventRetention: -time.Hour, Batch: 5},
			mockFunc: func(_ *gomock.Controller) *authretention.Service {
				return authretention.New(nil, nil, nil, nil)
			},
		},
		{
			name:  "only sessions enabled",
			input: authretention.PurgeInput{Now: now, SessionGrace: time.Hour, Batch: 5},
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				sessions := authretention_mock.NewMockpurger(ctrl)

				gomock.InOrder(
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 2}, nil),
				)

				return authretention.New(txm, sessions, nil, nil)
			},
			want: authretention.PurgeResult{Sessions: 2},
		},
		{
			name:  "only events enabled",
			input: authretention.PurgeInput{Now: now, EventRetention: 24 * time.Hour, Batch: 5},
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				sessionEvents := authretention_mock.NewMockpurger(ctrl)
				patEvents := authretention_mock.NewMockpurger(ctrl)

				gomock.InOrder(
					expectTx(txm),
					sessionEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 3}, nil),
					expectTx(txm),
					patEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 4}, nil),
				)

				return authretention.New(txm, nil, sessionEvents, patEvents)
			},
			want: authretention.PurgeResult{SessionEvents: 3, PATEvents: 4},
		},
		{
			name:  "multi-batch walks resume after Next, one transaction per batch",
			input: both,
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				sessions := authretention_mock.NewMockpurger(ctrl)
				sessionEvents := authretention_mock.NewMockpurger(ctrl)
				patEvents := authretention_mock.NewMockpurger(ctrl)

				gomock.InOrder(
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 1, Next: "s5"}, nil),
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "s5", 5).
						Return(storage.PurgeBatch{Deleted: 4, Next: "s10"}, nil),
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "s10", 5).
						Return(storage.PurgeBatch{Deleted: 0}, nil),
					expectTx(txm),
					sessionEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 5, Next: "e5"}, nil),
					expectTx(txm),
					sessionEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "e5", 5).
						Return(storage.PurgeBatch{Deleted: 2}, nil),
					expectTx(txm),
					patEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 3, Next: "p5"}, nil),
					expectTx(txm),
					patEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "p5", 5).
						Return(storage.PurgeBatch{Deleted: 1}, nil),
				)

				return authretention.New(txm, sessions, sessionEvents, patEvents)
			},
			want: authretention.PurgeResult{Sessions: 5, SessionEvents: 7, PATEvents: 4},
		},
		{
			name:  "sessions purger error stops the pass",
			input: both,
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				sessions := authretention_mock.NewMockpurger(ctrl)

				gomock.InOrder(
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "", 5).
						Return(storage.PurgeBatch{}, errDB),
				)

				return authretention.New(
					txm,
					sessions,
					authretention_mock.NewMockpurger(ctrl),
					authretention_mock.NewMockpurger(ctrl),
				)
			},
			errIs:   errDB,
			wantErr: "purge sessions: purge batch: db down",
		},
		{
			name:  "an error in a later batch keeps the earlier batches' count",
			input: both,
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				sessions := authretention_mock.NewMockpurger(ctrl)

				gomock.InOrder(
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 2, Next: "s5"}, nil),
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "s5", 5).
						Return(storage.PurgeBatch{}, errDB),
				)

				return authretention.New(
					txm,
					sessions,
					authretention_mock.NewMockpurger(ctrl),
					authretention_mock.NewMockpurger(ctrl),
				)
			},
			errIs:   errDB,
			wantErr: "purge sessions: purge batch: db down",
			want:    authretention.PurgeResult{Sessions: 2},
		},
		{
			name:  "session events error stops before PAT events",
			input: both,
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				sessions := authretention_mock.NewMockpurger(ctrl)
				sessionEvents := authretention_mock.NewMockpurger(ctrl)

				gomock.InOrder(
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 3}, nil),
					expectTx(txm),
					sessionEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "", 5).
						Return(storage.PurgeBatch{}, errDB),
				)

				return authretention.New(txm, sessions, sessionEvents, authretention_mock.NewMockpurger(ctrl))
			},
			errIs:   errDB,
			wantErr: "purge session events: purge batch: db down",
			want:    authretention.PurgeResult{Sessions: 3},
		},
		{
			name:  "PAT events error",
			input: both,
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				sessions := authretention_mock.NewMockpurger(ctrl)
				sessionEvents := authretention_mock.NewMockpurger(ctrl)
				patEvents := authretention_mock.NewMockpurger(ctrl)

				gomock.InOrder(
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), sessionCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 1}, nil),
					expectTx(txm),
					sessionEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "", 5).
						Return(storage.PurgeBatch{Deleted: 2}, nil),
					expectTx(txm),
					patEvents.EXPECT().
						PurgeBefore(gomock.Any(), eventCutoff, "", 5).
						Return(storage.PurgeBatch{}, errDB),
				)

				return authretention.New(txm, sessions, sessionEvents, patEvents)
			},
			errIs:   errDB,
			wantErr: "purge pat events: purge batch: db down",
			want:    authretention.PurgeResult{Sessions: 1, SessionEvents: 2},
		},
		{
			name:  "a transaction that cannot open stops the pass",
			input: both,
			mockFunc: func(ctrl *gomock.Controller) *authretention.Service {
				txm := storage_mock.NewMockManager(ctrl)
				txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).Return(errTx)

				return authretention.New(
					txm,
					authretention_mock.NewMockpurger(ctrl),
					authretention_mock.NewMockpurger(ctrl),
					authretention_mock.NewMockpurger(ctrl),
				)
			},
			errIs:   errTx,
			wantErr: "purge sessions: purge batch: tx refused",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut := tt.mockFunc(ctrl)

			got, err := sut.Purge(t.Context(), tt.input)

			assert.Equal(t, tt.want, got)

			if tt.errIs != nil || tt.wantErr != "" {
				if tt.errIs != nil {
					require.ErrorIs(t, err, tt.errIs)
				}

				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}

func TestService_Purge_ContextCancelled(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	input := authretention.PurgeInput{
		Now:            now,
		SessionGrace:   time.Hour,
		EventRetention: 24 * time.Hour,
		Batch:          5,
	}

	tests := []struct {
		name     string
		mockFunc func(context.Context, *gomock.Controller) (*authretention.Service, context.Context)
		wantErr  string
		want     authretention.PurgeResult
	}{
		{
			name: "an already cancelled context touches nothing",
			mockFunc: func(
				ctx context.Context,
				ctrl *gomock.Controller,
			) (*authretention.Service, context.Context) {
				ctx, cancel := context.WithCancel(ctx)
				cancel()

				return authretention.New(
					storage_mock.NewMockManager(ctrl),
					authretention_mock.NewMockpurger(ctrl),
					authretention_mock.NewMockpurger(ctrl),
					authretention_mock.NewMockpurger(ctrl),
				), ctx
			},
			wantErr: "purge sessions: purge interrupted: context canceled",
		},
		{
			name: "cancellation between batches stops before the next one",
			mockFunc: func(
				ctx context.Context,
				ctrl *gomock.Controller,
			) (*authretention.Service, context.Context) {
				ctx, cancel := context.WithCancel(ctx)

				txm := storage_mock.NewMockManager(ctrl)
				sessions := authretention_mock.NewMockpurger(ctrl)

				// The walk is not done, but the caller is shutting down: the
				// next batch must not start.
				gomock.InOrder(
					expectTx(txm),
					sessions.EXPECT().
						PurgeBefore(gomock.Any(), now.Add(-time.Hour), "", 5).
						DoAndReturn(func(context.Context, time.Time, string, int) (storage.PurgeBatch, error) {
							cancel()

							return storage.PurgeBatch{Deleted: 2, Next: "s5"}, nil
						}),
				)

				return authretention.New(
					txm,
					sessions,
					authretention_mock.NewMockpurger(ctrl),
					authretention_mock.NewMockpurger(ctrl),
				), ctx
			},
			wantErr: "purge sessions: purge interrupted: context canceled",
			want:    authretention.PurgeResult{Sessions: 2},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut, ctx := tt.mockFunc(t.Context(), ctrl)

			got, err := sut.Purge(ctx, input)

			require.ErrorIs(t, err, context.Canceled)
			require.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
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
