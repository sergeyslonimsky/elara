package etcdv3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	mocketcd "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

func TestMaintenanceServer_Snapshot(t *testing.T) {
	t.Parallel()

	small := snapshotBytes(100)
	twoChunks := snapshotBytes(2 * snapshotChunkSize)
	twoChunksAndOne := snapshotBytes(2*snapshotChunkSize + 1)
	odd := snapshotBytes(3*snapshotChunkSize + 17)
	three := snapshotBytes(3 * snapshotChunkSize)

	tests := []struct {
		name string
		// src is what the stream must carry on success.
		src      []byte
		failAt   int // the 1-based Send that fails; 0 never fails
		mockFunc func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context)
		errIs    error
		wantCode codes.Code
		// wantSent is how many messages a failed stream sent before stopping.
		wantSent int
	}{
		{
			name: "smaller than one chunk",
			src:  small,
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{data: small, size: int64(len(small))}), ctx
			},
		},
		{
			name: "empty database sends the checksum only",
			src:  []byte{},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{}), ctx
			},
		},
		{
			name: "exact multiple of the chunk size sends no empty chunk",
			src:  twoChunks,
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{data: twoChunks, size: int64(len(twoChunks))}), ctx
			},
		},
		{
			name: "one byte past a multiple of the chunk size",
			src:  twoChunksAndOne,
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{
					data: twoChunksAndOne,
					size: int64(len(twoChunksAndOne)),
				}), ctx
			},
		},
		{
			name: "odd-sized writes are re-chunked",
			src:  odd,
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{
					data:   odd,
					size:   int64(len(odd)),
					pieces: []int{1, 4097, snapshotChunkSize - 1, snapshotChunkSize + 1, 100},
				}), ctx
			},
		},
		{
			name: "fewer bytes than announced sends no checksum",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{data: small, size: int64(len(small)) + 10}), ctx
			},
			wantCode: codes.Internal,
			wantSent: 1,
		},
		{
			name: "more bytes than announced sends no checksum",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{data: small, size: int64(len(small)) - 10}), ctx
			},
			wantCode: codes.Internal,
			wantSent: 1,
		},
		{
			name:   "send failing mid-stream stops it",
			failAt: 2,
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				return snapshotServer(ctx, ctrl, &fakeSnapshot{data: three, size: int64(len(three))}), ctx
			},
			wantCode: codes.Internal,
			wantSent: 1,
		},
		{
			name: "cancelled stream",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				ctx, cancel := context.WithCancel(ctx)
				cancel()

				return snapshotServer(ctx, ctrl, &fakeSnapshot{data: three, size: int64(len(three))}), ctx
			},
			wantCode: codes.Canceled,
		},
		{
			name: "snapshotter failure is internal",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				snaps := mocketcd.NewMocksnapshotter(ctrl)
				snaps.EXPECT().Snapshot(ctx, gomock.Any()).Return(errors.New("secret cause"))

				return NewMaintenanceServer(nil, nil, nil, snaps, prodAuthz()), ctx
			},
			wantCode: codes.Internal,
		},
		{
			name: "service token is denied before the snapshotter is asked",
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*MaintenanceServer, context.Context) {
				ctx = authctx.WithPrincipal(ctx, tokenPrincipal(domain.RoleAdmin, "*"))

				// No expectation: a call fails the test.
				return NewMaintenanceServer(nil, nil, nil, mocketcd.NewMocksnapshotter(ctrl), prodAuthz()), ctx
			},
			errIs: rpctypes.ErrGRPCPermissionDenied,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, ctx := tt.mockFunc(authDisabledCtx(t), gomock.NewController(t))
			stream := &fakeSnapshotStream{ctx: ctx, failAt: tt.failAt}

			err := s.Snapshot(&etcdserverpb.SnapshotRequest{}, stream)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Empty(t, stream.resps)

				return
			}
			if tt.wantCode != codes.OK {
				require.Equal(t, tt.wantCode, status.Code(err), "error: %v", err)
				assert.NotContains(t, err.Error(), "secret cause", "the cause must not reach the client")
				require.Len(t, stream.resps, tt.wantSent)

				for _, resp := range stream.resps {
					assert.NotEqual(t, sha256.Size, len(resp.GetBlob()), "no checksum is sent")
				}

				return
			}
			require.NoError(t, err)
			assertSnapshotStream(t, tt.src, stream.resps)
		})
	}
}

// fakeSnapshot is a storage.Snapshot over data that announces size and writes
// data in pieces of the given sizes, cycling, or all at once without them.
type fakeSnapshot struct {
	data   []byte
	size   int64
	pieces []int
}

func (f *fakeSnapshot) Size() int64 { return f.size }

func (f *fakeSnapshot) WriteTo(w io.Writer) (int64, error) {
	var total int64

	rest := f.data
	for i := 0; len(rest) > 0; i++ {
		n := len(rest)
		if len(f.pieces) > 0 {
			n = min(n, f.pieces[i%len(f.pieces)])
		}

		written, err := w.Write(rest[:n])
		total += int64(written)

		if err != nil {
			return total, err
		}

		rest = rest[n:]
	}

	return total, nil
}

// fakeSnapshotStream records every message sent; Send fails like a real
// stream once its context is done, and with an error at its failAt-th call.
type fakeSnapshotStream struct {
	grpc.ServerStream

	ctx    context.Context //nolint:containedctx // a stream carries its context
	failAt int
	resps  []*etcdserverpb.SnapshotResponse
	calls  int
}

func (f *fakeSnapshotStream) Context() context.Context { return f.ctx }

func (f *fakeSnapshotStream) Send(resp *etcdserverpb.SnapshotResponse) error {
	f.calls++

	if err := f.ctx.Err(); err != nil {
		return status.FromContextError(err).Err()
	}

	if f.calls == f.failAt {
		return errors.New("connection reset")
	}

	f.resps = append(f.resps, resp)

	return nil
}

// snapshotServer is a MaintenanceServer whose snapshotter hands fn snap.
func snapshotServer(ctx context.Context, ctrl *gomock.Controller, snap storage.Snapshot) *MaintenanceServer {
	snaps := mocketcd.NewMocksnapshotter(ctrl)
	snaps.EXPECT().Snapshot(ctx, gomock.Any()).DoAndReturn(
		func(_ context.Context, fn func(storage.Snapshot) error) error { return fn(snap) },
	)

	return NewMaintenanceServer(nil, nil, nil, snaps, prodAuthz())
}

// snapshotBytes is n bytes of a pattern that does not repeat every chunk.
func snapshotBytes(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(i*7 + i/251)
	}

	return out
}

// assertSnapshotStream checks resps is src as etcd streams it: full chunks
// counting the remaining bytes down, then the sha256 of src.
func assertSnapshotStream(t *testing.T, src []byte, resps []*etcdserverpb.SnapshotResponse) {
	t.Helper()

	require.NotEmpty(t, resps)

	wantChunks := (len(src) + snapshotChunkSize - 1) / snapshotChunkSize
	require.Len(t, resps, wantChunks+1, "the chunks and the checksum")

	var (
		got     []byte
		backing = make(map[*byte]bool)
	)

	for i, resp := range resps[:wantChunks] {
		blob := resp.GetBlob()
		got = append(got, blob...)

		if i < wantChunks-1 {
			assert.Len(t, blob, snapshotChunkSize, "chunk %d is full", i)
		}
		assert.NotEmpty(t, blob, "chunk %d", i)
		assert.Equal(t, uint64(len(src)-len(got)), resp.GetRemainingBytes(), "chunk %d", i)
		assert.Equal(t, storageVersion(), resp.GetVersion(), "chunk %d", i)

		first := &blob[:1][0]
		assert.False(t, backing[first], "chunk %d reuses an earlier buffer", i)
		backing[first] = true
	}

	assert.True(t, bytes.Equal(src, got), "the chunks carry the source bytes")

	sum := sha256.Sum256(src)
	last := resps[len(resps)-1]
	assert.Equal(t, sum[:], last.GetBlob(), "the last message is the sha256")
	assert.Zero(t, last.GetRemainingBytes())
	assert.Equal(t, storageVersion(), last.GetVersion())
}
