package etcdv3_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
	etcdv3_mock "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

func TestMaintenanceServer_HashKVWithoutHasher(t *testing.T) {
	t.Parallel()

	authz := &recordingAuthz{}
	s := etcdv3.NewMaintenanceServer(fakeRevisionRepo{rev: 1}, authz)

	_, err := s.HashKV(seamCtx(t), &etcdserverpb.HashKVRequest{})

	assert.Equal(t, codes.Unimplemented, status.Code(err))
	assert.Empty(t, authz.snapshot(), "an unserved RPC asks nothing")
}

func TestMaintenanceServer_HashKV(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		revision int64
		authzErr error
		// mockFunc sets the hasher's answer; a hasher with no expectation
		// fails the test when it is asked at all.
		mockFunc func(hasher *etcdv3_mock.MockkvHasher)
		errIs    error
		wantCode codes.Code
		want     *etcdserverpb.HashKVResponse
	}{
		{
			name:     "current revision",
			revision: 0,
			mockFunc: func(hasher *etcdv3_mock.MockkvHasher) {
				hasher.EXPECT().HashKV(gomock.Any(), int64(0)).
					Return(configuc.KVHash{Hash: 0xdeadbeef, Revision: 42}, nil)
			},
			want: &etcdserverpb.HashKVResponse{Hash: 0xdeadbeef, HashRevision: 42, CompactRevision: 42},
		},
		{
			name:     "requested revision is passed on",
			revision: 42,
			mockFunc: func(hasher *etcdv3_mock.MockkvHasher) {
				hasher.EXPECT().HashKV(gomock.Any(), int64(42)).
					Return(configuc.KVHash{Hash: 7, Revision: 42}, nil)
			},
			want: &etcdserverpb.HashKVResponse{Hash: 7, HashRevision: 42, CompactRevision: 42},
		},
		{
			name:     "denied before the hasher is asked",
			authzErr: fmt.Errorf("%w: requires a superadmin owner", domain.ErrForbidden),
			mockFunc: func(*etcdv3_mock.MockkvHasher) {},
			errIs:    rpctypes.ErrGRPCPermissionDenied,
		},
		{
			name:     "future revision",
			revision: 43,
			mockFunc: func(hasher *etcdv3_mock.MockkvHasher) {
				hasher.EXPECT().HashKV(gomock.Any(), int64(43)).
					Return(configuc.KVHash{}, fmt.Errorf("hash kv: %w", domain.ErrFutureRevision))
			},
			errIs: rpctypes.ErrGRPCFutureRev,
		},
		{
			name:     "past revision is compacted",
			revision: 41,
			mockFunc: func(hasher *etcdv3_mock.MockkvHasher) {
				hasher.EXPECT().HashKV(gomock.Any(), int64(41)).
					Return(configuc.KVHash{}, fmt.Errorf("hash kv: %w", domain.ErrRevisionUnavailable))
			},
			errIs: rpctypes.ErrGRPCCompacted,
		},
		{
			name:     "any other failure is internal",
			revision: 0,
			mockFunc: func(hasher *etcdv3_mock.MockkvHasher) {
				hasher.EXPECT().HashKV(gomock.Any(), int64(0)).
					Return(configuc.KVHash{}, errors.New("secret cause"))
			},
			wantCode: codes.Internal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hasher := etcdv3_mock.NewMockkvHasher(gomock.NewController(t))
			tt.mockFunc(hasher)

			authz := &recordingAuthz{err: tt.authzErr}
			s := etcdv3.NewMaintenanceServer(fakeRevisionRepo{rev: 1}, authz, etcdv3.WithHashKV(hasher))

			got, err := s.HashKV(seamCtx(t), &etcdserverpb.HashKVRequest{Revision: tt.revision})

			assert.Equal(t, []authzCall{operationCall(domain.EtcdOpHashKV)}, authz.snapshot())

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			if tt.wantCode != codes.OK {
				require.Equal(t, tt.wantCode, status.Code(err))
				assert.NotContains(t, err.Error(), "secret cause", "the cause must not reach the client")

				return
			}
			require.NoError(t, err)
			assert.True(t,
				proto.Equal(tt.want, withoutHeader(t, got, tt.want.GetHashRevision())),
				"got %v, want %v", got, tt.want)
		})
	}
}
