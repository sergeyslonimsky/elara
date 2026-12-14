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

func TestService_KeepAlive(t *testing.T) {
	t.Parallel()

	const ttl = 30 * time.Second

	refs := []domain.KeyRef{{Namespace: "prod", Path: "/lock/leader"}}
	errDenied := errors.New("denied")

	tests := []struct {
		name string
		id   int64
		cfg  lease.Config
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
			// 5s of drift on a 30s lease is under the half-TTL threshold. This is
			// the common case — a client pings every ~TTL/3 — and it is exactly
			// the write the throttle exists to avoid.
			name: "a small renewal answers without touching the store",
			id:   1,
			cfg:  lease.Config{CheckpointThreshold: 0.5},
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(1)).Return(liveLease(1, ttl, 25*time.Second), nil)
				m.leases.EXPECT().KeysOf(gomock.Any(), int64(1)).Return(refs, nil)
			},
			wantSeen: [][]domain.KeyRef{refs},
		},
		{
			name: "a large renewal is persisted",
			id:   1,
			cfg:  lease.Config{CheckpointThreshold: 0.5},
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(1)).Return(liveLease(1, ttl, time.Second), nil)
				m.leases.EXPECT().KeysOf(gomock.Any(), int64(1)).Return(refs, nil)
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().Renew(gomock.Any(), int64(1), gomock.Any()).Return(nil)
			},
			wantSeen: [][]domain.KeyRef{refs},
		},
		{
			name: "a zero threshold persists every renewal",
			id:   1,
			cfg:  lease.Config{CheckpointThreshold: 0},
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(1)).Return(liveLease(1, ttl, 29*time.Second), nil)
				m.leases.EXPECT().KeysOf(gomock.Any(), int64(1)).Return(refs, nil)
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().Renew(gomock.Any(), int64(1), gomock.Any()).Return(nil)
			},
			wantSeen: [][]domain.KeyRef{refs},
		},
		{
			// A lease with nothing attached still asks: the authorizer decides
			// what an empty set means, not the usecase.
			name: "a lease holding nothing is still authorized",
			id:   1,
			cfg:  lease.Config{CheckpointThreshold: 0.5},
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(1)).Return(liveLease(1, ttl, 25*time.Second), nil)
				m.leases.EXPECT().KeysOf(gomock.Any(), int64(1)).Return(nil, nil)
			},
			wantSeen: [][]domain.KeyRef{nil},
		},
		{
			// No Renew expectation, and a renewal that would have been persisted
			// (1s left of 30s), so a refusal that still renewed would fail here.
			name:         "a refused key set is not renewed",
			id:           1,
			cfg:          lease.Config{CheckpointThreshold: 0.5},
			authorizeErr: errDenied,
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(1)).Return(liveLease(1, ttl, time.Second), nil)
				m.leases.EXPECT().KeysOf(gomock.Any(), int64(1)).Return(refs, nil)
			},
			wantSeen: [][]domain.KeyRef{refs},
			errIs:    errDenied,
			wantErr:  "keepalive lease 1: authorize lease keys: denied",
		},
		{
			// Its keys may already be gone, so the lease the client thinks it holds
			// no longer exists in any useful sense — and there is nothing to ask.
			name: "an expired lease is neither authorized nor resurrected",
			id:   1,
			cfg:  lease.Config{CheckpointThreshold: 0.5},
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(1)).Return(liveLease(1, ttl, -time.Second), nil)
				m.leases.EXPECT().KeysOf(gomock.Any(), int64(1)).Return(refs, nil)
			},
			errIs: domain.ErrLeaseExpired,
		},
		{
			name: "an unknown lease reports not-found",
			id:   404,
			cfg:  lease.Config{CheckpointThreshold: 0.5},
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(404)).Return(nil, storage.ErrResourceNotFound)
			},
			errIs: domain.ErrLeaseNotFound,
		},
		{
			name: "a failing renewal write is reported",
			id:   1,
			cfg:  lease.Config{CheckpointThreshold: 0},
			mockFunc: func(m mocks) {
				expectPassthroughReadTx(m)
				m.leases.EXPECT().Get(gomock.Any(), int64(1)).Return(liveLease(1, ttl, time.Second), nil)
				m.leases.EXPECT().KeysOf(gomock.Any(), int64(1)).Return(nil, nil)
				expectPassthroughTx(m, 1)
				m.leases.EXPECT().Renew(gomock.Any(), int64(1), gomock.Any()).Return(errors.New("disk full"))
			},
			wantSeen: [][]domain.KeyRef{nil},
			wantErr:  "keepalive lease tx: renew lease: disk full",
		},
		{
			// Fail closed: a caller that forgot to pass one must not renew
			// anything, and the store is not even read.
			name:         "a missing authorizer is refused",
			id:           1,
			cfg:          lease.Config{CheckpointThreshold: 0.5},
			noAuthorizer: true,
			mockFunc:     func(mocks) {},
			errIs:        domain.ErrForbidden,
			wantErr:      "keepalive lease 1: forbidden: no key authorizer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t, tt.cfg)
			tt.mockFunc(m)

			authorize, seen := recordingAuthorizer(tt.authorizeErr)
			if tt.noAuthorizer {
				authorize = nil
			}

			l, err := svc.KeepAlive(t.Context(), tt.id, authorize)

			assert.Equal(t, tt.wantSeen, *seen)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			}

			if tt.errIs != nil || tt.wantErr != "" {
				assert.Nil(t, l)

				return
			}

			require.NoError(t, err)
			// The client is promised a full TTL even when nothing was written.
			assert.WithinDuration(t, time.Now().Add(ttl), l.ExpiresAt, time.Second)
		})
	}
}
