package config_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/config"
)

func TestService_Delete(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    config.DeleteInput
		mockFunc func(ctx context.Context, m mocks)
		errIs    error
		wantErr  string
	}{
		{
			name: "success",
			input: config.DeleteInput{
				Namespace: "prod",
				Path:      "/app/config.json",
			},
			mockFunc: func(ctx context.Context, m mocks) {
				m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(
					func(ctx context.Context, fn func(context.Context) error) error {
						return fn(ctx)
					},
				)

				m.storage.EXPECT().Delete(gomock.Any(), "/app/config.json", "prod").Return(int64(10), nil)
				m.watcher.EXPECT().NotifyDeleted(gomock.Any(), "/app/config.json", "prod", int64(10))
			},
		},
		{
			name: "not found publishes nothing",
			input: config.DeleteInput{
				Namespace: "prod",
				Path:      "/app/missing.json",
			},
			mockFunc: func(_ context.Context, m mocks) {
				m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(
					func(ctx context.Context, fn func(context.Context) error) error {
						return fn(ctx)
					},
				)

				m.storage.EXPECT().
					Delete(gomock.Any(), "/app/missing.json", "prod").
					Return(int64(0), domain.ErrNotFound)
			},
			errIs: domain.ErrNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)

			ctx := t.Context()
			tt.mockFunc(ctx, m)

			err := svc.Delete(ctx, tt.input)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
		})
	}
}
