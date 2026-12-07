package etcdauth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestService_ListRoles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks)
		wantErr  string
		want     []string
	}{
		{
			name: "group names sorted",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.groups.EXPECT().ListAll(txCtx).Return([]*domain.Group{
					{Name: "superadmin"},
					{Name: "devs"},
					{Name: "ops"},
				}, nil)
			},
			want: []string{"devs", "ops", "superadmin"},
		},
		{
			name: "no groups",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.groups.EXPECT().ListAll(txCtx).Return(nil, nil)
			},
			want: []string{},
		},
		{
			name: "list failure",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.groups.EXPECT().ListAll(txCtx).Return(nil, errors.New("disk"))
			},
			wantErr: "etcd auth: list groups: disk",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t)
			ctx := t.Context()
			tt.mockFunc(ctx, m)

			got, err := svc.ListRoles(ctx)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
