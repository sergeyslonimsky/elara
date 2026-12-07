package config_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestService_Compact(t *testing.T) {
	t.Parallel()

	// Every case expects RevisionBounds only: the mocks are strict, so any
	// write — or any move of the compacted revision — fails the test.
	tests := []struct {
		name     string
		revision int64
		mockFunc func(ctx context.Context, m mocks)
		errIs    error
		wantErr  string
		want     int64
	}{
		{
			name:     "above the current revision is in the future",
			revision: 11,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10, Compacted: 4}, nil)
			},
			errIs: domain.ErrFutureRevision,
		},
		{
			name:     "a future revision names both revisions",
			revision: 11,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10, Compacted: 4}, nil)
			},
			wantErr: "compact at 11, current 10: revision is in the future",
		},
		{
			name:     "at the compacted revision is unavailable",
			revision: 4,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10, Compacted: 4}, nil)
			},
			errIs: domain.ErrRevisionUnavailable,
		},
		{
			name:     "below the compacted revision is unavailable",
			revision: 2,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10, Compacted: 4}, nil)
			},
			wantErr: "compact at 2, compacted 4: revision is no longer available",
		},
		{
			name:     "revision 0 on a never-compacted store succeeds, as from etcd's -1",
			revision: 0,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10}, nil)
			},
			want: 10,
		},
		{
			name:     "revision -1 on a never-compacted store is unavailable",
			revision: -1,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10}, nil)
			},
			errIs: domain.ErrRevisionUnavailable,
		},
		{
			name:     "between the bounds answers the current revision",
			revision: 7,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10, Compacted: 4}, nil)
			},
			want: 10,
		},
		{
			name:     "the current revision itself succeeds",
			revision: 10,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{Current: 10, Compacted: 4}, nil)
			},
			want: 10,
		},
		{
			name:     "bounds failure",
			revision: 7,
			mockFunc: func(ctx context.Context, m mocks) {
				m.kv.EXPECT().RevisionBounds(ctx).Return(domain.RevisionBounds{}, errors.New("disk"))
			},
			wantErr: "compact: disk",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)

			ctx := t.Context()
			tt.mockFunc(ctx, m)

			got, err := svc.Compact(ctx, tt.revision)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Zero(t, got)

				return
			}

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Zero(t, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
