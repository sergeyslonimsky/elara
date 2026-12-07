package config_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/config"
)

// readTxKey marks the context the read transaction hands its callback, so a
// repo call made outside that transaction does not match its expectation.
type readTxKey struct{}

// inReadTx makes the transaction manager run the callback with a context that
// only the read transaction carries, and returns that context.
func inReadTx(ctx context.Context, m mocks) context.Context {
	txCtx := context.WithValue(ctx, readTxKey{}, true)

	m.txm.EXPECT().WithReadTx(ctx, gomock.Any()).DoAndReturn(
		func(_ context.Context, fn func(context.Context) error) error {
			return fn(txCtx)
		},
	)

	return txCtx
}

// walking answers a WalkKVs call by visiting kvs in order, stopping at the
// first visit error the way the repository does.
func walking(kvs []*domain.KVPair) func(context.Context, func(*domain.KVPair) error) error {
	return func(_ context.Context, visit func(*domain.KVPair) error) error {
		for _, kv := range kvs {
			if err := visit(kv); err != nil {
				return err
			}
		}

		return nil
	}
}

// expectStore answers one HashKV read: the current revision, then the whole
// key space, both from inside the read transaction.
func expectStore(ctx context.Context, m mocks, current int64, kvs []*domain.KVPair) {
	txCtx := inReadTx(ctx, m)
	m.kv.EXPECT().CurrentRevisionValue(txCtx).Return(current, nil)
	m.kv.EXPECT().WalkKVs(txCtx, gomock.Any()).DoAndReturn(walking(kvs))
}

func TestService_HashKV(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		revision int64
		mockFunc func(ctx context.Context, m mocks)
		errIs    error
		wantErr  string
		want     config.KVHash
	}{
		{
			name:     "revision 0 hashes the current revision",
			revision: 0,
			mockFunc: func(ctx context.Context, m mocks) {
				expectStore(ctx, m, 7, nil)
			},
			want: config.KVHash{Hash: 0, Revision: 7},
		},
		{
			name:     "the current revision is hashed",
			revision: 7,
			mockFunc: func(ctx context.Context, m mocks) {
				expectStore(ctx, m, 7, nil)
			},
			want: config.KVHash{Hash: 0, Revision: 7},
		},
		{
			// Pins the hash input byte for byte: the value was computed by
			// the earlier RangeQuery-based implementation, so streaming the
			// keys must not change what a store hashes to.
			name:     "golden hash of a fixed key space",
			revision: 0,
			mockFunc: func(ctx context.Context, m mocks) {
				expectStore(ctx, m, 5, []*domain.KVPair{
					{
						Namespace: "dev", Path: "/empty", Value: nil,
						CreateRevision: 5, ModRevision: 5, Version: 1,
					},
					{
						Namespace: "prod", Path: "/a", Value: []byte("one"),
						CreateRevision: 2, ModRevision: 3, Version: 2,
					},
					{
						Namespace: "prod", Path: "/b", Value: []byte("two"),
						CreateRevision: 4, ModRevision: 4, Version: 1, Lease: 9,
					},
				})
			},
			want: config.KVHash{Hash: 0xbb92ffae, Revision: 5},
		},
		{
			name:     "a future revision is refused before the keys are read",
			revision: 8,
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.kv.EXPECT().CurrentRevisionValue(txCtx).Return(int64(7), nil)
			},
			errIs: domain.ErrFutureRevision,
		},
		{
			name:     "a future revision names both revisions",
			revision: 8,
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.kv.EXPECT().CurrentRevisionValue(txCtx).Return(int64(7), nil)
			},
			wantErr: "hash kv: revision 8, current 7: revision is in the future",
		},
		{
			name:     "a past revision is unavailable",
			revision: 6,
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.kv.EXPECT().CurrentRevisionValue(txCtx).Return(int64(7), nil)
			},
			errIs: domain.ErrRevisionUnavailable,
		},
		{
			name:     "the first revision is unavailable once the store moved on",
			revision: 1,
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.kv.EXPECT().CurrentRevisionValue(txCtx).Return(int64(7), nil)
			},
			wantErr: "hash kv: revision 1, current 7: revision is no longer available",
		},
		{
			name:     "current revision failure",
			revision: 0,
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.kv.EXPECT().CurrentRevisionValue(txCtx).Return(int64(0), errors.New("disk"))
			},
			wantErr: "hash kv: current revision: disk",
		},
		{
			name:     "walk failure",
			revision: 0,
			mockFunc: func(ctx context.Context, m mocks) {
				txCtx := inReadTx(ctx, m)
				m.kv.EXPECT().CurrentRevisionValue(txCtx).Return(int64(7), nil)
				m.kv.EXPECT().WalkKVs(txCtx, gomock.Any()).Return(errors.New("disk"))
			},
			wantErr: "hash kv: walk: disk",
		},
		{
			name:     "read transaction failure",
			revision: 0,
			mockFunc: func(ctx context.Context, m mocks) {
				m.txm.EXPECT().WithReadTx(ctx, gomock.Any()).Return(errors.New("closed"))
			},
			wantErr: "hash kv: closed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)

			ctx := t.Context()
			tt.mockFunc(ctx, m)

			got, err := svc.HashKV(ctx, tt.revision)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Equal(t, config.KVHash{}, got)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Equal(t, config.KVHash{}, got)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_HashKV_Content(t *testing.T) {
	t.Parallel()

	// base builds a fresh two-key store, so each case can change one field
	// without touching another case's data.
	base := func(change func(kvs []*domain.KVPair)) []*domain.KVPair {
		kvs := []*domain.KVPair{
			{
				Namespace: "prod", Path: "/a", Value: []byte("one"),
				CreateRevision: 2, ModRevision: 3, Version: 2, Lease: 0,
			},
			{
				Namespace: "prod", Path: "/b", Value: []byte("two"),
				CreateRevision: 4, ModRevision: 4, Version: 1, Lease: 9,
			},
		}
		change(kvs)

		return kvs
	}
	unchanged := func([]*domain.KVPair) {}

	tests := []struct {
		name      string
		other     []*domain.KVPair
		wantEqual bool
	}{
		{name: "equal key spaces hash the same", other: base(unchanged), wantEqual: true},
		{name: "namespace", other: base(func(kvs []*domain.KVPair) { kvs[0].Namespace = "dev" })},
		{name: "path", other: base(func(kvs []*domain.KVPair) { kvs[0].Path = "/c" })},
		{name: "value", other: base(func(kvs []*domain.KVPair) { kvs[1].Value = []byte("TWO") })},
		{name: "create revision", other: base(func(kvs []*domain.KVPair) { kvs[1].CreateRevision = 3 })},
		{name: "mod revision", other: base(func(kvs []*domain.KVPair) { kvs[0].ModRevision = 4 })},
		{name: "version", other: base(func(kvs []*domain.KVPair) { kvs[0].Version = 3 })},
		{name: "lease", other: base(func(kvs []*domain.KVPair) { kvs[1].Lease = 10 })},
		{name: "lease attached", other: base(func(kvs []*domain.KVPair) { kvs[0].Lease = 1 })},
		{
			name: "key and value boundary",
			other: base(func(kvs []*domain.KVPair) {
				kvs[0].Path, kvs[0].Value = "/ao", []byte("ne")
			}),
		},
		{name: "a key less", other: base(unchanged)[:1]},
		{name: "empty store", other: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			ctx := t.Context()

			gomock.InOrder(
				m.txm.EXPECT().WithReadTx(ctx, gomock.Any()).DoAndReturn(
					func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) },
				),
				m.txm.EXPECT().WithReadTx(ctx, gomock.Any()).DoAndReturn(
					func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) },
				),
			)
			m.kv.EXPECT().CurrentRevisionValue(ctx).Return(int64(4), nil).Times(2)
			gomock.InOrder(
				m.kv.EXPECT().WalkKVs(ctx, gomock.Any()).DoAndReturn(walking(base(unchanged))),
				m.kv.EXPECT().WalkKVs(ctx, gomock.Any()).DoAndReturn(walking(tt.other)),
			)

			want, err := svc.HashKV(ctx, 0)
			require.NoError(t, err)

			got, err := svc.HashKV(ctx, 0)
			require.NoError(t, err)

			assert.Equal(t, want.Revision, got.Revision)

			if tt.wantEqual {
				assert.Equal(t, want.Hash, got.Hash)

				return
			}

			assert.NotEqual(t, want.Hash, got.Hash)
		})
	}
}
