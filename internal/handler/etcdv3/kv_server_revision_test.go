package etcdv3_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// revisionErrorCases are the usecase errors a read at an unanswerable revision
// produces, and the etcd error each must reach the client as.
func revisionErrorCases() []struct {
	name    string
	ucErr   error
	errIs   error
	errCode codes.Code
} {
	return []struct {
		name    string
		ucErr   error
		errIs   error
		errCode codes.Code
	}{
		{
			name:  "future revision maps to etcd's future-revision error",
			ucErr: fmt.Errorf("range: revision 10, current 5: %w", domain.ErrFutureRevision),
			errIs: rpctypes.ErrGRPCFutureRev,
		},
		{
			name:  "unavailable revision maps to etcd's compacted error",
			ucErr: fmt.Errorf("range: revision 2, compacted 4: %w", domain.ErrRevisionUnavailable),
			errIs: rpctypes.ErrGRPCCompacted,
		},
		{
			name:    "any other error stays internal",
			ucErr:   errors.New("boom"),
			errCode: codes.Internal,
		},
	}
}

func TestKVServer_Range_RevisionErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range revisionErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			uc.rangeErr = tt.ucErr
			s := etcdv3.NewKVServer(uc, testAuthz())

			_, err := s.Range(t.Context(), &etcdserverpb.RangeRequest{Key: []byte("/ns/x"), Revision: 10})

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.errCode, status.Code(err))
		})
	}
}

func TestKVServer_Txn_RevisionErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range revisionErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			uc.txnErr = fmt.Errorf("txn tx: txn range: %w", tt.ucErr)
			s := etcdv3.NewKVServer(uc, testAuthz())

			_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
				Success: []*etcdserverpb.RequestOp{
					{Request: &etcdserverpb.RequestOp_RequestPut{
						RequestPut: &etcdserverpb.PutRequest{Key: []byte("/ns/a"), Value: []byte("x")},
					}},
					{Request: &etcdserverpb.RequestOp_RequestRange{
						RequestRange: &etcdserverpb.RangeRequest{Key: []byte("/ns/b"), Revision: 10},
					}},
				},
			})

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.errCode, status.Code(err))
		})
	}
}
