package etcdauth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

func TestService_UserRoles(t *testing.T) {
	t.Parallel()

	alice := &domain.User{
		ID:    uuid.MustParse("00000000-0000-0000-0000-00000000000a"),
		Email: "alice@example.com",
	}

	tests := []struct {
		name     string
		input    string
		mockFunc func(ctx context.Context, m mocks)
		errIs    error
		wantErr  string
		want     []string
	}{
		{
			name:  "roles sorted",
			input: "alice@example.com",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.users.EXPECT().GetByEmail(txCtx, "alice@example.com").Return(alice, nil)
				m.access.EXPECT().UserGroupNames(alice.ID.String()).Return([]string{"ops", "devs", "superadmin"}, nil)
			},
			want: []string{"devs", "ops", "superadmin"},
		},
		{
			name:  "email is normalized as at login",
			input: " Alice@Example.COM ",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.users.EXPECT().GetByEmail(txCtx, "alice@example.com").Return(alice, nil)
				m.access.EXPECT().UserGroupNames(alice.ID.String()).Return([]string{"devs"}, nil)
			},
			want: []string{"devs"},
		},
		{
			name:  "user in no group",
			input: "alice@example.com",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.users.EXPECT().GetByEmail(txCtx, "alice@example.com").Return(alice, nil)
				m.access.EXPECT().UserGroupNames(alice.ID.String()).Return(nil, nil)
			},
			want: nil,
		},
		{
			name:     "unparsable name is not found without a lookup",
			input:    "not-an-email",
			mockFunc: func(context.Context, mocks) {},
			errIs:    domain.ErrNotFound,
		},
		{
			name:     "empty name is not found without a lookup",
			input:    "  ",
			mockFunc: func(context.Context, mocks) {},
			errIs:    domain.ErrNotFound,
		},
		{
			name:  "unknown user from storage is not found",
			input: "nobody@example.com",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.users.EXPECT().GetByEmail(txCtx, "nobody@example.com").Return(nil, storage.ErrResourceNotFound)
			},
			errIs: domain.ErrNotFound,
		},
		{
			name:  "unknown user from domain is not found",
			input: "nobody@example.com",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.users.EXPECT().GetByEmail(txCtx, "nobody@example.com").Return(nil, domain.ErrNotFound)
			},
			wantErr: `etcd auth: user "nobody@example.com": not found`,
		},
		{
			name:  "user lookup failure",
			input: "alice@example.com",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.users.EXPECT().GetByEmail(txCtx, "alice@example.com").Return(nil, errors.New("disk"))
			},
			wantErr: "etcd auth: get user: disk",
		},
		{
			name:  "group membership failure",
			input: "alice@example.com",
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.users.EXPECT().GetByEmail(txCtx, "alice@example.com").Return(alice, nil)
				m.access.EXPECT().UserGroupNames(alice.ID.String()).Return(nil, errors.New("casbin"))
			},
			wantErr: "etcd auth: user groups: casbin",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t)
			ctx := t.Context()
			tt.mockFunc(ctx, m)

			got, err := svc.UserRoles(ctx, tt.input)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
