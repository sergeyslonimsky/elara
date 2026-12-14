package etcdv3_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	etcdv3_mock "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

// fakeRangeStream is the server side of a RangeStream call: it serves ctx and
// collects every chunk sent, or fails every Send with sendErr. The embedded
// ServerStream is nil; RangeStream uses only Context and Send.
type fakeRangeStream struct {
	grpc.ServerStream

	ctx     context.Context //nolint:containedctx // a stream carries its call's context
	sendErr error
	chunks  []*etcdserverpb.RangeResponse
}

func (f *fakeRangeStream) Context() context.Context {
	return f.ctx
}

func (f *fakeRangeStream) Send(resp *etcdserverpb.RangeStreamResponse) error {
	if f.sendErr != nil {
		return f.sendErr
	}

	f.chunks = append(f.chunks, resp.GetRangeResponse())

	return nil
}

// rangeChunk is what a test checks of one chunk: the keys it carries and the
// fields only the last chunk may carry.
type rangeChunk struct {
	Keys      []string
	HasHeader bool
	Revision  int64
	More      bool
	Count     int64
}

func summarizeChunks(chunks []*etcdserverpb.RangeResponse) []rangeChunk {
	out := make([]rangeChunk, 0, len(chunks))
	for _, c := range chunks {
		rc := rangeChunk{
			HasHeader: c.GetHeader() != nil,
			Revision:  c.GetHeader().GetRevision(),
			More:      c.GetMore(),
			Count:     c.GetCount(),
		}
		for _, kv := range c.GetKvs() {
			rc.Keys = append(rc.Keys, string(kv.GetKey()))
		}

		out = append(out, rc)
	}

	return out
}

// streamPairs is the keys /ns/kNN for NN in [from, to].
func streamPairs(from, to int) []*domain.KVPair {
	out := make([]*domain.KVPair, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, &domain.KVPair{
			Namespace:      "ns",
			Path:           fmt.Sprintf("/k%02d", i),
			Value:          []byte("v"),
			CreateRevision: 2,
			ModRevision:    3,
			Version:        1,
		})
	}

	return out
}

// streamKeys is the encoded keys of streamPairs(from, to).
func streamKeys(from, to int) []string {
	out := make([]string, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("/ns/k%02d", i))
	}

	return out
}

// rangeResult is what the usecase answers for a read that returned kvs.
func rangeResult(kvs []*domain.KVPair, revision int64, more bool) configuc.KVRangeResult {
	return configuc.KVRangeResult{KVs: kvs, Revision: revision, More: more, Count: int64(len(kvs))}
}

func mustKeyRange(start, end string) domain.KeyRange {
	kr, err := domain.NewKeyRange([]byte(start), []byte(end))
	if err != nil {
		panic(err)
	}

	return kr
}

func TestKVServer_RangeStream(t *testing.T) {
	t.Parallel()

	const (
		key      = "/ns/a"
		rangeEnd = "/ns/z"
	)

	tests := []struct {
		name     string
		req      *etcdserverpb.RangeRequest
		sendErr  error
		mockFunc func(context.Context, *gomock.Controller) (*etcdv3.KVServer, context.Context)
		errIs    error
		wantErr  string
		want     []rangeChunk
	}{
		{
			name: "empty key is refused before reading",
			req:  &etcdserverpb.RangeRequest{},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			errIs: rpctypes.ErrGRPCEmptyKey,
		},
		{
			name: "undecodable key is refused before reading",
			req:  &etcdserverpb.RangeRequest{Key: []byte("nokey")},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			wantErr: `invalid key encoding: "nokey"`,
		},
		{
			name: "descending sort is unimplemented",
			req: &etcdserverpb.RangeRequest{
				Key:        []byte(key),
				SortOrder:  etcdserverpb.RangeRequest_DESCEND,
				SortTarget: etcdserverpb.RangeRequest_KEY,
			},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			wantErr: "RangeStream does not support custom sort orders",
		},
		{
			name: "ascending sort on another target is unimplemented",
			req: &etcdserverpb.RangeRequest{
				Key:        []byte(key),
				SortOrder:  etcdserverpb.RangeRequest_ASCEND,
				SortTarget: etcdserverpb.RangeRequest_MOD,
			},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			wantErr: "RangeStream does not support custom sort orders",
		},
		{
			name: "min create revision is unimplemented",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), MinCreateRevision: 1},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			wantErr: "RangeStream does not support revision filters",
		},
		{
			name: "max create revision is unimplemented",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), MaxCreateRevision: 1},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			wantErr: "RangeStream does not support revision filters",
		},
		{
			name: "min mod revision is unimplemented",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), MinModRevision: 1},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			wantErr: "RangeStream does not support revision filters",
		},
		{
			name: "max mod revision is unimplemented",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), MaxModRevision: 1},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			wantErr: "RangeStream does not support revision filters",
		},
		{
			name: "denied range never reaches the usecase",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				ctx = authctx.WithPrincipal(ctx, scoped([]string{"other"}, domain.RoleReader))

				return etcdv3.NewKVServer(etcdv3_mock.NewMockKVUsecase(ctrl), testAuthz()), ctx
			},
			errIs: rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name: "range in one chunk carries header, more and count",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10}).
					Return(rangeResult(streamPairs(1, 3), int64(7), false), nil)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{Keys: streamKeys(1, 3), HasHeader: true, Revision: 7, Count: 3},
			},
		},
		{
			name: "ascending key sort is accepted",
			req: &etcdserverpb.RangeRequest{
				Key:        []byte(key),
				RangeEnd:   []byte(rangeEnd),
				SortOrder:  etcdserverpb.RangeRequest_ASCEND,
				SortTarget: etcdserverpb.RangeRequest_KEY,
			},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10}).
					Return(rangeResult(streamPairs(1, 2), int64(7), false), nil)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{Keys: streamKeys(1, 2), HasHeader: true, Revision: 7, Count: 2},
			},
		},
		{
			name: "keys only is passed to every read",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), KeysOnly: true},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10, KeysOnly: true}).
					Return(rangeResult(streamPairs(1, 1), int64(7), false), nil)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{Keys: streamKeys(1, 1), HasHeader: true, Revision: 7, Count: 1},
			},
		},
		{
			name: "later chunk starts after the last key at the first chunk's revision",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				gomock.InOrder(
					uc.EXPECT().
						RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10}).
						Return(rangeResult(streamPairs(1, 10), int64(7), true), nil),
					uc.EXPECT().
						RangeQuery(
							ctx,
							mustKeyRange("/ns/k10\x00", rangeEnd),
							configuc.KVRangeOpts{Limit: 20, Revision: 7},
						).
						Return(rangeResult(streamPairs(11, 12), int64(9), false), nil),
				)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{Keys: streamKeys(1, 10)},
				{Keys: streamKeys(11, 12), HasHeader: true, Revision: 7, Count: 12},
			},
		},
		{
			name: "request revision is kept on every chunk",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), Revision: 5},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				gomock.InOrder(
					uc.EXPECT().
						RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10, Revision: 5}).
						Return(rangeResult(streamPairs(1, 10), int64(7), true), nil),
					uc.EXPECT().
						RangeQuery(
							ctx,
							mustKeyRange("/ns/k10\x00", rangeEnd),
							configuc.KVRangeOpts{Limit: 20, Revision: 5},
						).
						Return(rangeResult(streamPairs(11, 11), int64(7), false), nil),
				)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{Keys: streamKeys(1, 10)},
				{Keys: streamKeys(11, 11), HasHeader: true, Revision: 7, Count: 11},
			},
		},
		{
			name: "limit within the first chunk counts the rest of the range",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), Limit: 3},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				gomock.InOrder(
					uc.EXPECT().
						RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 3}).
						Return(rangeResult(streamPairs(1, 3), int64(7), true), nil),
					uc.EXPECT().
						RangeQuery(
							ctx,
							mustKeyRange("/ns/k03\x00", rangeEnd),
							configuc.KVRangeOpts{Revision: 7, KeysOnly: true},
						).
						Return(rangeResult(streamPairs(4, 7), int64(7), false), nil),
				)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{Keys: streamKeys(1, 3), HasHeader: true, Revision: 7, More: true, Count: 7},
			},
		},
		{
			name: "limit across chunks shrinks the last chunk and counts the rest",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), Limit: 15},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				gomock.InOrder(
					uc.EXPECT().
						RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10}).
						Return(rangeResult(streamPairs(1, 10), int64(7), true), nil),
					uc.EXPECT().
						RangeQuery(
							ctx,
							mustKeyRange("/ns/k10\x00", rangeEnd),
							configuc.KVRangeOpts{Limit: 5, Revision: 7},
						).
						Return(rangeResult(streamPairs(11, 15), int64(7), true), nil),
					uc.EXPECT().
						RangeQuery(
							ctx,
							mustKeyRange("/ns/k15\x00", rangeEnd),
							configuc.KVRangeOpts{Revision: 7, KeysOnly: true},
						).
						Return(rangeResult(streamPairs(16, 17), int64(7), false), nil),
				)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{Keys: streamKeys(1, 10)},
				{Keys: streamKeys(11, 15), HasHeader: true, Revision: 7, More: true, Count: 17},
			},
		},
		{
			name: "count only is one chunk with header and count",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), CountOnly: true},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{KeysOnly: true}).
					Return(rangeResult(streamPairs(1, 4), int64(7), false), nil)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{HasHeader: true, Revision: 7, Count: 4},
			},
		},
		{
			name: "count only at a revision reads at it",
			req: &etcdserverpb.RangeRequest{
				Key:       []byte(key),
				RangeEnd:  []byte(rangeEnd),
				CountOnly: true,
				Revision:  5,
			},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Revision: 5, KeysOnly: true}).
					Return(rangeResult(streamPairs(1, 2), int64(7), false), nil)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			want: []rangeChunk{
				{HasHeader: true, Revision: 7, Count: 2},
			},
		},
		{
			name: "count only read error stays internal",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), CountOnly: true},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{KeysOnly: true}).
					Return(configuc.KVRangeResult{}, errors.New("boom"))

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			wantErr: "range stream: boom",
		},
		{
			name: "future revision maps to etcd's future-revision error",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), Revision: 10},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10, Revision: 10}).
					Return(configuc.KVRangeResult{}, fmt.Errorf("range: revision 10, current 5: %w", domain.ErrFutureRevision))

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			errIs: rpctypes.ErrGRPCFutureRev,
		},
		{
			name: "prune overtaking a later chunk maps to etcd's compacted error",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				gomock.InOrder(
					uc.EXPECT().
						RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10}).
						Return(rangeResult(streamPairs(1, 10), int64(7), true), nil),
					uc.EXPECT().
						RangeQuery(
							ctx,
							mustKeyRange("/ns/k10\x00", rangeEnd),
							configuc.KVRangeOpts{Limit: 20, Revision: 7},
						).
						Return(configuc.KVRangeResult{},
							fmt.Errorf("range: revision 7, compacted 8: %w", domain.ErrRevisionUnavailable)),
				)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			errIs: rpctypes.ErrGRPCCompacted,
		},
		{
			name: "any other read error stays internal",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10}).
					Return(configuc.KVRangeResult{}, errors.New("boom"))

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			wantErr: "range stream: boom",
		},
		{
			name: "error counting the rest after the limit is returned",
			req:  &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd), Limit: 3},
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				gomock.InOrder(
					uc.EXPECT().
						RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 3}).
						Return(rangeResult(streamPairs(1, 3), int64(7), true), nil),
					uc.EXPECT().
						RangeQuery(
							ctx,
							mustKeyRange("/ns/k03\x00", rangeEnd),
							configuc.KVRangeOpts{Revision: 7, KeysOnly: true},
						).
						Return(configuc.KVRangeResult{}, errors.New("boom")),
				)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			wantErr: "range stream: boom",
		},
		{
			name:    "send error is returned",
			req:     &etcdserverpb.RangeRequest{Key: []byte(key), RangeEnd: []byte(rangeEnd)},
			sendErr: errors.New("stream closed"),
			mockFunc: func(ctx context.Context, ctrl *gomock.Controller) (*etcdv3.KVServer, context.Context) {
				uc := etcdv3_mock.NewMockKVUsecase(ctrl)
				uc.EXPECT().
					RangeQuery(ctx, mustKeyRange(key, rangeEnd), configuc.KVRangeOpts{Limit: 10}).
					Return(rangeResult(streamPairs(1, 10), int64(7), true), nil)

				return etcdv3.NewKVServer(uc, testAuthz()), ctx
			},
			wantErr: "stream closed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			sut, ctx := tt.mockFunc(t.Context(), ctrl)
			stream := &fakeRangeStream{ctx: ctx, sendErr: tt.sendErr}

			err := sut.RangeStream(tt.req, stream)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, summarizeChunks(stream.chunks))
		})
	}
}
