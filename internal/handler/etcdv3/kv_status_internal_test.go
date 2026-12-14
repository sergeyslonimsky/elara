package etcdv3

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestToKVStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		op, path string
		errIs    error
		wantCode codes.Code
		wantMsg  string
	}{
		{
			// The wrap validateNamespaceUnlocked produces when a config inside
			// a locked namespace is mutated: etcd clients must see config-only
			// wording even when the cause is namespace-level.
			name: "namespace lock is normalized to the config message",
			err: fmt.Errorf(
				"put: %w",
				fmt.Errorf("namespace %q: %w", "prod", domain.ErrNamespaceLocked),
			),
			op: "put", path: "/foo.json",
			wantCode: codes.FailedPrecondition,
			wantMsg:  `put: config "/foo.json" is locked`,
		},
		{
			name: "config lock uses the same path-based message",
			err:  fmt.Errorf("delete: %w", domain.NewLockedError("/foo.json")),
			op:   "delete range", path: "/foo.json",
			wantCode: codes.FailedPrecondition,
			wantMsg:  `delete range: config "/foo.json" is locked`,
		},
		{
			name:     "missing lease is etcd's lease not found",
			err:      fmt.Errorf("txn tx: txn put: put key: lease 7: %w", domain.ErrLeaseNotFound),
			op:       "txn",
			errIs:    rpctypes.ErrGRPCLeaseNotFound,
			wantCode: codes.NotFound,
			wantMsg:  "etcdserver: requested lease not found",
		},
		{
			name:     "expired lease is etcd's lease not found",
			err:      fmt.Errorf("put key: lease 7: %w", domain.ErrLeaseExpired),
			op:       "put",
			errIs:    rpctypes.ErrGRPCLeaseNotFound,
			wantCode: codes.NotFound,
			wantMsg:  "etcdserver: requested lease not found",
		},
		{
			name:     "ignore_lease on a missing key is etcd's key not found",
			err:      fmt.Errorf("ignore_lease %q: %w", "/foo.json", domain.ErrKeyNotFound),
			op:       "put",
			errIs:    rpctypes.ErrGRPCKeyNotFound,
			wantCode: codes.InvalidArgument,
			wantMsg:  "etcdserver: key not found",
		},
		{
			name:     "an unrecognised error stays internal without its cause",
			err:      errors.New("put content: bbolt: database not open"),
			op:       "put",
			wantCode: codes.Internal,
			wantMsg:  "put: internal error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := toKVStatus(t.Context(), tt.err, tt.op, tt.path)

			if tt.errIs != nil {
				require.ErrorIs(t, got, tt.errIs)
			}

			st, ok := status.FromError(got)
			require.True(t, ok, "result must be a gRPC status")

			assert.Equal(t, tt.wantCode, st.Code())
			assert.Equal(t, tt.wantMsg, st.Message())
		})
	}
}
