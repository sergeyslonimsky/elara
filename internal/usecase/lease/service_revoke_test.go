package lease_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/usecase/lease"
)

func TestService_Revoke(t *testing.T) {
	t.Parallel()

	refs := []domain.KeyRef{
		{Namespace: "prod", Path: "/lock/leader"},
		{Namespace: "prod", Path: "/lock/worker"},
	}

	errDenied := errors.New("denied")

	tests := []struct {
		name string
		id   int64
		// noAuthorizer passes a nil KeysAuthorizer.
		noAuthorizer bool
		authorizeErr error
		mockFunc     func(m mocks)
		// wantSeen is every key set the authorizer was asked about.
		wantSeen [][]domain.KeyRef
		errIs    error
		wantErr  string
	}{
		{
			name: "deletes every key the lease held",
			id:   1,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().Revoke(gomock.Any(), int64(1)).Return(refs, nil)
				m.keys.EXPECT().DeleteKeys(gomock.Any(), refs, false).Return(nil, int64(9), nil)
			},
			// Exactly what the lease record held — the set being deleted, not
			// one read separately before the transaction.
			wantSeen: [][]domain.KeyRef{refs},
		},
		{
			// No DeleteKeys expectation: an empty set must not reach the write
			// path, where it would otherwise be a no-op that still opens the door
			// to a wasted revision. It is still authorized, though: the authorizer
			// decides what an empty set means.
			name: "a lease holding nothing deletes nothing but is still authorized",
			id:   1,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().Revoke(gomock.Any(), int64(1)).Return(nil, nil)
			},
			wantSeen: [][]domain.KeyRef{nil},
		},
		{
			// No DeleteKeys expectation: the refusal must abort the transaction
			// before any key is touched, so the lease drop rolls back with it.
			name:         "a refused key set rolls the revoke back",
			id:           1,
			authorizeErr: errDenied,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().Revoke(gomock.Any(), int64(1)).Return(refs, nil)
			},
			wantSeen: [][]domain.KeyRef{refs},
			errIs:    errDenied,
			wantErr:  "revoke lease 1: authorize lease keys: denied",
		},
		{
			name: "an unknown lease reports not-found without asking",
			id:   404,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().
					Revoke(gomock.Any(), int64(404)).
					Return(nil, storage.ErrResourceNotFound)
			},
			errIs: domain.ErrLeaseNotFound,
		},
		{
			name: "a failing key delete is reported",
			id:   1,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().Revoke(gomock.Any(), int64(1)).Return(refs, nil)
				m.keys.EXPECT().DeleteKeys(gomock.Any(), refs, false).Return(nil, int64(0), errors.New("disk full"))
			},
			wantSeen: [][]domain.KeyRef{refs},
			wantErr:  "revoke lease 1: delete lease keys: disk full",
		},
		{
			// Fail closed, and before a transaction is opened: no WithTx
			// expectation, so opening one fails the test.
			name:         "a missing authorizer is refused",
			id:           1,
			noAuthorizer: true,
			mockFunc:     func(mocks) {},
			errIs:        domain.ErrForbidden,
			wantErr:      "revoke lease 1: forbidden: no key authorizer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t, lease.Config{})
			tt.mockFunc(m)

			authorize, seen := recordingAuthorizer(tt.authorizeErr)
			if tt.noAuthorizer {
				authorize = nil
			}

			err := svc.Revoke(t.Context(), tt.id, authorize)

			assert.Equal(t, tt.wantSeen, *seen)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			}

			if tt.errIs != nil || tt.wantErr != "" {
				return
			}

			require.NoError(t, err)
		})
	}
}

func TestService_RevokeExpired(t *testing.T) {
	t.Parallel()

	now := time.Now()

	t.Run("revokes each due lease in its own transaction", func(t *testing.T) {
		t.Parallel()

		svc, m := setupService(t, lease.Config{})
		m.leases.EXPECT().ExpiredBefore(gomock.Any(), now, 10).Return([]int64{1, 2}, nil)
		expectPassthroughTx(m, 2)
		m.leases.EXPECT().Revoke(gomock.Any(), int64(1)).Return(nil, nil)
		m.leases.EXPECT().Revoke(gomock.Any(), int64(2)).Return(nil, nil)

		revoked, err := svc.RevokeExpired(t.Context(), now, 10)
		require.NoError(t, err)
		assert.Equal(t, 2, revoked)
	})

	t.Run("a lease that vanished mid-sweep is not an error", func(t *testing.T) {
		t.Parallel()

		// A client revoked it between the scan and the write. The sweep's job is
		// that the lease ends up revoked, not that this call did it.
		svc, m := setupService(t, lease.Config{})
		m.leases.EXPECT().ExpiredBefore(gomock.Any(), now, 0).Return([]int64{1}, nil)
		expectPassthroughTx(m, 1)
		m.leases.EXPECT().
			Revoke(gomock.Any(), int64(1)).
			Return(nil, storage.ErrResourceNotFound)

		revoked, err := svc.RevokeExpired(t.Context(), now, 0)
		require.NoError(t, err)
		assert.Zero(t, revoked)
	})

	t.Run("one stuck lease does not hold up the rest", func(t *testing.T) {
		t.Parallel()

		// A locked namespace is the realistic case: an operator froze it, and the
		// keys of a lease living there cannot be deleted right now.
		locked := errors.New("namespace is locked")

		svc, m := setupService(t, lease.Config{})
		m.leases.EXPECT().ExpiredBefore(gomock.Any(), now, 0).Return([]int64{1, 2}, nil)
		expectPassthroughTx(m, 2)
		m.leases.EXPECT().
			Revoke(gomock.Any(), int64(1)).
			Return([]domain.KeyRef{{Namespace: "frozen", Path: "/a"}}, nil)
		m.keys.EXPECT().DeleteKeys(gomock.Any(), gomock.Any(), false).Return(nil, int64(0), locked)
		m.leases.EXPECT().Revoke(gomock.Any(), int64(2)).Return(nil, nil)

		revoked, err := svc.RevokeExpired(t.Context(), now, 0)
		require.ErrorIs(t, err, locked)
		assert.Equal(t, 1, revoked, "the healthy lease is still revoked")
	})

	t.Run("nothing due is not an error", func(t *testing.T) {
		t.Parallel()

		svc, m := setupService(t, lease.Config{})
		m.leases.EXPECT().ExpiredBefore(gomock.Any(), now, 0).Return(nil, nil)

		revoked, err := svc.RevokeExpired(t.Context(), now, 0)
		require.NoError(t, err)
		assert.Zero(t, revoked)
	})
}
