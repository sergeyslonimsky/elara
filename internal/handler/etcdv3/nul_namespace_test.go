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

// A path holding NUL would file its revision records among another key's
// ("/a\x00b" sorts inside the records of "/a"), so no such key is written.
func TestKVServer_RefusesNULInWrittenPath(t *testing.T) {
	t.Parallel()

	const nulPath = "/ns/a\x00b"

	tests := []struct {
		name string
		call func(*etcdv3.KVServer) error
	}{
		{
			name: "Put",
			call: func(s *etcdv3.KVServer) error {
				_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{Key: []byte(nulPath), Value: []byte("v")})

				return err
			},
		},
		{
			name: "Txn put in success branch",
			call: func(s *etcdv3.KVServer) error {
				_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
					Success: []*etcdserverpb.RequestOp{putOp(nulPath)},
				})

				return err
			},
		},
		{
			name: "Txn put in failure branch",
			call: func(s *etcdv3.KVServer) error {
				_, err := s.Txn(t.Context(), &etcdserverpb.TxnRequest{
					Failure: []*etcdserverpb.RequestOp{putOp(nulPath)},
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
			assert.Contains(t, status.Convert(err).Message(), "invalid key encoding")
			assert.Empty(t, uc.pairs, "nothing was written")
			assert.Zero(t, uc.txnCallCount(), "the usecase was not reached")
		})
	}
}

// Range bounds keep accepting NUL in the path: clients page with
// start = lastKey + "\x00", which names no stored key.
func TestKVServer_Range_NULInStartBoundAccepted(t *testing.T) {
	t.Parallel()

	uc := newFakeKVUsecase()
	s := etcdv3.NewKVServer(uc, testAuthz())

	for _, k := range []string{"/ns/a", "/ns/b"} {
		_, err := s.Put(t.Context(), &etcdserverpb.PutRequest{Key: []byte(k), Value: []byte("v")})
		require.NoError(t, err)
	}

	resp, err := s.Range(t.Context(), &etcdserverpb.RangeRequest{
		Key: []byte("/ns/a\x00"), RangeEnd: []byte("/ns/c"),
	})
	require.NoError(t, err)

	keys := make([]string, 0, len(resp.GetKvs()))
	for _, kv := range resp.GetKvs() {
		keys = append(keys, string(kv.GetKey()))
	}

	assert.Equal(t, []string{"/ns/b"}, keys)
}
