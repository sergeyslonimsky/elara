package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

func liveLease(id int64) *domain.Lease {
	return &domain.Lease{
		ID:        id,
		TTL:       time.Minute,
		GrantedAt: time.Now(),
		ExpiresAt: time.Now().Add(time.Minute),
	}
}

func TestService_PutKey_LeaseClaims(t *testing.T) {
	t.Parallel()

	const (
		namespace = "prod"
		path      = "/lock/leader"
	)

	ref := domain.KeyRef{Namespace: namespace, Path: path}

	tests := []struct {
		name     string
		lease    domain.LeaseAssignment
		mockFunc func(m mocks)
		// wantLease is the lease the published event's KV reports.
		wantLease int64
	}{
		{
			name:      "attaching a new key records the claim",
			lease:     domain.LeaseAssignment{ID: 5},
			wantLease: 5,
			mockFunc: func(m mocks) {
				m.leases.EXPECT().Get(gomock.Any(), int64(5)).Return(liveLease(5), nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), namespace, path, []byte("v"), domain.LeaseAssignment{ID: 5}).
					Return(nil, int64(1), nil)
				m.leases.EXPECT().AttachKey(gomock.Any(), int64(5), ref).Return(nil)
			},
		},
		{
			name:      "moving to another lease detaches the old claim first",
			lease:     domain.LeaseAssignment{ID: 6},
			wantLease: 6,
			mockFunc: func(m mocks) {
				m.leases.EXPECT().Get(gomock.Any(), int64(6)).Return(liveLease(6), nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), namespace, path, []byte("v"), domain.LeaseAssignment{ID: 6}).
					Return(&domain.KVPair{Namespace: namespace, Path: path, Lease: 5}, int64(2), nil)
				m.leases.EXPECT().DetachKey(gomock.Any(), int64(5), ref).Return(nil)
				m.leases.EXPECT().AttachKey(gomock.Any(), int64(6), ref).Return(nil)
			},
		},
		{
			name:  "a zero lease detaches without reattaching",
			lease: domain.LeaseAssignment{},
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					PutKey(gomock.Any(), namespace, path, []byte("v"), domain.LeaseAssignment{}).
					Return(&domain.KVPair{Namespace: namespace, Path: path, Lease: 5}, int64(2), nil)
				m.leases.EXPECT().DetachKey(gomock.Any(), int64(5), ref).Return(nil)
			},
		},
		{
			name:      "rewriting a key under the same lease touches no index",
			lease:     domain.LeaseAssignment{ID: 5},
			wantLease: 5,
			mockFunc: func(m mocks) {
				m.leases.EXPECT().Get(gomock.Any(), int64(5)).Return(liveLease(5), nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), namespace, path, []byte("v"), domain.LeaseAssignment{ID: 5}).
					Return(&domain.KVPair{Namespace: namespace, Path: path, Lease: 5}, int64(2), nil)
			},
		},
		{
			name:      "ignore_lease keeps the existing claim in place",
			lease:     domain.LeaseAssignment{Ignore: true},
			wantLease: 5,
			mockFunc: func(m mocks) {
				// The existence check that ignore_lease needs, satisfied.
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey(path), int64(1), int64(0), true).
					Return([]*domain.KVPair{{Namespace: namespace, Path: path, Lease: 5}}, false, nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), namespace, path, []byte("v"), domain.LeaseAssignment{Ignore: true}).
					Return(&domain.KVPair{Namespace: namespace, Path: path, Lease: 5}, int64(2), nil)
			},
		},
		{
			name:  "a write with no lease at all never consults the index",
			lease: domain.LeaseAssignment{},
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					PutKey(gomock.Any(), namespace, path, []byte("v"), domain.LeaseAssignment{}).
					Return(nil, int64(1), nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			expectNamespacesRegistered(m)
			capture := &notifyCapture{}
			captureNotifications(m, capture)

			m.schemaValidator.EXPECT().
				Validate(gomock.Any(), namespace, path, "v", gomock.Any()).
				Return(nil)
			expectPassthroughTx(m, 1)
			tt.mockFunc(m)

			_, _, err := svc.PutKey(t.Context(), configuc.KVPutOp{
				Namespace: namespace, Path: path, Value: []byte("v"), Lease: tt.lease,
			})
			require.NoError(t, err)

			kvs := capture.kvs()
			require.Len(t, kvs, 1)
			require.NotNil(t, kvs[0], "the event carries the key as the write left it")
			assert.Equal(t, tt.wantLease, kvs[0].Lease)
		})
	}
}

func TestService_PutKey_LeaseRejections(t *testing.T) {
	t.Parallel()

	const (
		namespace = "prod"
		path      = "/lock/leader"
	)

	tests := []struct {
		name     string
		lease    domain.LeaseAssignment
		mockFunc func(m mocks)
		errIs    error
	}{
		{
			name:  "unknown lease",
			lease: domain.LeaseAssignment{ID: 404},
			mockFunc: func(m mocks) {
				m.leases.EXPECT().
					Get(gomock.Any(), int64(404)).
					Return(nil, storage.ErrResourceNotFound)
			},
			errIs: domain.ErrLeaseNotFound,
		},
		{
			name:  "expired lease",
			lease: domain.LeaseAssignment{ID: 7},
			mockFunc: func(m mocks) {
				m.leases.EXPECT().Get(gomock.Any(), int64(7)).Return(&domain.Lease{
					ID:        7,
					TTL:       time.Minute,
					ExpiresAt: time.Now().Add(-time.Minute),
				}, nil)
			},
			errIs: domain.ErrLeaseExpired,
		},
		{
			name:  "ignore_lease on a key that does not exist",
			lease: domain.LeaseAssignment{Ignore: true},
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey(path), int64(1), int64(0), true).
					Return(nil, false, nil)
			},
			errIs: domain.ErrKeyNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)

			m.schemaValidator.EXPECT().
				Validate(gomock.Any(), namespace, path, "v", gomock.Any()).
				Return(nil)
			expectPassthroughTx(m, 1)
			tt.mockFunc(m)

			// No PutKey expectation on purpose: the guard runs before the write,
			// so a rejected Put must not reach storage at all.
			_, _, err := svc.PutKey(t.Context(), configuc.KVPutOp{
				Namespace: namespace, Path: path, Value: []byte("v"), Lease: tt.lease,
			})
			require.ErrorIs(t, err, tt.errIs)
		})
	}
}

func TestService_DeleteKeys(t *testing.T) {
	t.Parallel()

	refs := []domain.KeyRef{
		{Namespace: "prod", Path: "/lock/leader"},
		{Namespace: "prod", Path: "/plain.json"},
	}

	stored := func() []*domain.KVPair {
		return []*domain.KVPair{
			{
				Namespace: "prod", Path: "/lock/leader", Value: []byte("node-a"),
				CreateRevision: 2, ModRevision: 4, Version: 2, Lease: 5,
			},
			{
				Namespace:      "prod",
				Path:           "/plain.json",
				Value:          []byte("{}"),
				CreateRevision: 3,
				ModRevision:    3,
				Version:        1,
			},
		}
	}

	tests := []struct {
		name        string
		returnPrev  bool
		wantDeleted []*domain.KVPair
	}{
		{
			name:        "returnPrev returns the full pairs",
			returnPrev:  true,
			wantDeleted: stored(),
		},
		{
			name:       "without returnPrev the pairs carry only key and lease",
			returnPrev: false,
			wantDeleted: []*domain.KVPair{
				{Namespace: "prod", Path: "/lock/leader", Lease: 5},
				{Namespace: "prod", Path: "/plain.json"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			capture := &notifyCapture{}
			captureNotifications(m, capture)

			expectPassthroughTx(m, 1)
			// Storage is always asked for the full pairs: the events need them.
			m.kv.EXPECT().
				DeleteKeys(gomock.Any(), refs, true).
				Return(stored(), int64(9), nil)
			// Only the leased key releases a claim; the unleased one has none to release.
			m.leases.EXPECT().
				DetachKey(gomock.Any(), int64(5), domain.KeyRef{Namespace: "prod", Path: "/lock/leader"}).
				Return(nil)

			deleted, rev, err := svc.DeleteKeys(t.Context(), refs, tt.returnPrev)
			require.NoError(t, err)
			assert.Equal(t, tt.wantDeleted, deleted)
			assert.Equal(t, int64(9), rev)

			_, _, published := capture.snapshot()
			require.Len(t, published, 2, "every deleted key is published, leased or not")
			assert.Equal(t, int64(9), published[0].revision)
			assert.Equal(t, int64(9), published[1].revision, "one revision for the whole set")
			assert.Equal(t, 1, capture.batchCount(), "the whole set is published in one batch")
			assert.Equal(t, stored(), capture.prevKVs(), "each event carries the full deleted pair")
		})
	}
}

func TestService_DeleteRangeKeys_ReleasesLeaseClaims(t *testing.T) {
	t.Parallel()

	// A key deleted through the ordinary range path has to release its claim too,
	// otherwise the index keeps growing and points at keys that no longer exist.
	svc, m, _ := setupService(t)
	captureNotifications(m, &notifyCapture{})

	expectPassthroughTx(m, 1)
	m.kv.EXPECT().
		DeleteRangeKeys(gomock.Any(), prodKey("/lock/leader"), true).
		Return([]*domain.KVPair{{Namespace: "prod", Path: "/lock/leader", Lease: 5}}, int64(3), nil)
	m.leases.EXPECT().
		DetachKey(gomock.Any(), int64(5), domain.KeyRef{Namespace: "prod", Path: "/lock/leader"}).
		Return(nil)

	_, _, err := svc.DeleteRangeKeys(t.Context(), prodKey("/lock/leader"), false)
	require.NoError(t, err)
}

func TestService_PutKey_IgnoreValue(t *testing.T) {
	t.Parallel()

	const path = "/lock/leader"

	stored := &domain.KVPair{
		Namespace: "prod", Path: path, Value: []byte("holder"),
		CreateRevision: 2, ModRevision: 4, Version: 3, Lease: 5,
	}

	tests := []struct {
		name     string
		mockFunc func(m mocks)
		errIs    error
		// wantKV is the KV the published event carries; nil when nothing is
		// published.
		wantKV *domain.KVPair
	}{
		{
			name: "the current value is written again under the new lease",
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey(path), int64(1), int64(0), false).
					Return([]*domain.KVPair{stored}, false, nil)
				m.leases.EXPECT().Get(gomock.Any(), int64(6)).Return(liveLease(6), nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), "prod", path, []byte("holder"), domain.LeaseAssignment{ID: 6}).
					Return(stored, int64(7), nil)
				m.leases.EXPECT().DetachKey(gomock.Any(), int64(5), domain.KeyRef{Namespace: "prod", Path: path})
				m.leases.EXPECT().AttachKey(gomock.Any(), int64(6), domain.KeyRef{Namespace: "prod", Path: path})
			},
			wantKV: &domain.KVPair{
				Namespace: "prod", Path: path, Value: []byte("holder"),
				CreateRevision: 2, ModRevision: 7, Version: 4, Lease: 6,
			},
		},
		{
			name: "a key that does not exist",
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey(path), int64(1), int64(0), false).
					Return(nil, false, nil)
			},
			errIs: domain.ErrKeyNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			expectNamespacesRegistered(m)
			capture := &notifyCapture{}
			captureNotifications(m, capture)
			expectPassthroughTx(m, 1)
			// No schema expectation: the stored value is not validated again.
			tt.mockFunc(m)

			_, _, err := svc.PutKey(t.Context(), configuc.KVPutOp{
				Namespace:   "prod",
				Path:        path,
				IgnoreValue: true,
				Lease:       domain.LeaseAssignment{ID: 6},
			})
			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Empty(t, capture.kvs())

				return
			}

			require.NoError(t, err)
			assert.Equal(t, []*domain.KVPair{tt.wantKV}, capture.kvs())
		})
	}
}
