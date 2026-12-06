package etcdv3_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// A namespace holding NUL would be stored as another namespace's key ("a" +
// NUL + "b" + NUL + "/c" reads back as namespace "a"), slipping past that
// namespace's lock, schema and scope. Every RPC refuses such a key before it
// reaches the usecase.
func TestKVServer_RefusesNULInNamespace(t *testing.T) {
	t.Parallel()

	const aliasing = "/a\x00b/c"

	tests := []struct {
		name string
		call func(*etcdv3.KVServer) error
	}{
		{
			name: "Put",
			call: func(s *etcdv3.KVServer) error {
				_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{Key: []byte(aliasing), Value: []byte("v")})

				return err
			},
		},
		{
			name: "Range bound",
			call: func(s *etcdv3.KVServer) error {
				_, err := s.Range(t.Context(), &etcdserverpb.RangeRequest{
					Key: []byte("/a/"), RangeEnd: []byte(aliasing),
				})

				return err
			},
		},
		{
			name: "Txn put",
			call: func(s *etcdv3.KVServer) error {
				_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
					Success: []*etcdserverpb.RequestOp{putOp(aliasing)},
				})

				return err
			},
		},
		{
			name: "Txn compare",
			call: func(s *etcdv3.KVServer) error {
				_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
					Compare: []*etcdserverpb.Compare{{Key: []byte(aliasing), Target: etcdserverpb.Compare_VERSION}},
				})

				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc := newFakeKVUsecase()
			s := etcdv3.NewKVServer(uc, testAuthz())

			err := tt.call(s)
			require.Error(t, err)
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
			assert.Empty(t, uc.pairs, "nothing was written")
			assert.Zero(t, uc.txnCallCount(), "the usecase was not reached")
		})
	}
}
