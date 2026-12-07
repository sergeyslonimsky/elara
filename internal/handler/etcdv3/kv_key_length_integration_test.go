//go:build integration

// Key length through clientv3 against the real etcd-compatible gRPC server:
// the storage files a key's revision records under namespace + path plus a
// fixed suffix, and bbolt caps a key at 32768 bytes. A key too long for that
// is the client's to fix, so it is refused as InvalidArgument, not Internal.
package etcdv3_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

// revisionRecordKeyOverhead is what a revision record key adds to namespace +
// path: two separators and a 16-byte revision suffix.
const revisionRecordKeyOverhead = 2 + 16

// maxRevisionRecordKey is bbolt's key size limit.
const maxRevisionRecordKey = 32768

func TestIntegration_KV_KeyTooLongForRevisionRecords(t *testing.T) {
	t.Parallel()

	const ns = "prod"

	// keyOfRecordLen returns the etcd key "/prod/<path>" whose revision record
	// key would be recordLen bytes long.
	keyOfRecordLen := func(recordLen int) string {
		pathLen := recordLen - revisionRecordKeyOverhead - len(ns)

		return "/" + ns + "/" + strings.Repeat("k", pathLen-1)
	}

	tests := []struct {
		name string
		// write performs the write of key and returns its error.
		write    func(t *testing.T, cli *clientv3.Client, key string) error
		key      string
		wantCode codes.Code
	}{
		{
			name: "put one byte over the limit",
			write: func(t *testing.T, cli *clientv3.Client, key string) error {
				t.Helper()

				_, err := cli.Put(t.Context(), key, "v")

				return err
			},
			key:      keyOfRecordLen(maxRevisionRecordKey + 1),
			wantCode: codes.InvalidArgument,
		},
		{
			name: "txn put one byte over the limit",
			write: func(t *testing.T, cli *clientv3.Client, key string) error {
				t.Helper()

				_, err := cli.Txn(t.Context()).Then(clientv3.OpPut(key, "v")).Commit()

				return err
			},
			key:      keyOfRecordLen(maxRevisionRecordKey + 1),
			wantCode: codes.InvalidArgument,
		},
		{
			name: "put exactly at the limit",
			write: func(t *testing.T, cli *clientv3.Client, key string) error {
				t.Helper()

				_, err := cli.Put(t.Context(), key, "v")

				return err
			},
			key:      keyOfRecordLen(maxRevisionRecordKey),
			wantCode: codes.OK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			cli := s.StartEtcd(t)

			err := tt.write(t, cli, tt.key)

			if tt.wantCode != codes.OK {
				require.Error(t, err)
				assert.Equal(t, tt.wantCode, status.Code(err), "%v", err)

				get, err := cli.Get(t.Context(), tt.key)
				require.NoError(t, err)
				assert.Empty(t, get.Kvs, "a refused write must not land in storage")

				return
			}

			require.NoError(t, err)

			get, err := cli.Get(t.Context(), tt.key)
			require.NoError(t, err)
			require.Len(t, get.Kvs, 1)
			assert.Equal(t, "v", string(get.Kvs[0].GetValue()))
		})
	}
}
