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

func TestPermissionDenied(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		reason string
		attrs  []any
	}{
		{name: "reason only", reason: "lease operations require a writer token"},
		{name: "reason with attrs", reason: "namespace not in token scope", attrs: []any{"namespace", "prod"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := permissionDenied(t.Context(), tt.reason, tt.attrs...)

			// The reason is logged, never sent: the wire message must be the
			// canonical one clientv3 maps to rpctypes.ErrPermissionDenied.
			require.ErrorIs(t, err, rpctypes.ErrGRPCPermissionDenied)
			assert.Equal(t, rpctypes.ErrPermissionDenied.Error(), status.Convert(err).Message())
		})
	}
}

func TestInvalidKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		key      []byte
		errIs    error
		wantCode codes.Code
		wantErr  string
	}{
		{
			name:  "nil key is etcd's empty-key error",
			key:   nil,
			errIs: rpctypes.ErrGRPCEmptyKey,
		},
		{
			name:  "zero-length key is etcd's empty-key error",
			key:   []byte{},
			errIs: rpctypes.ErrGRPCEmptyKey,
		},
		{
			name:     "key without a namespace is an Elara-specific invalid argument",
			key:      []byte("nokey"),
			wantCode: codes.InvalidArgument,
			wantErr:  `invalid key encoding: "nokey"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := invalidKey(tt.key)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			st := status.Convert(err)
			assert.Equal(t, tt.wantCode, st.Code())
			assert.Equal(t, tt.wantErr, st.Message())
		})
	}
}

func TestToLeaseStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		errIs    error
		wantCode codes.Code
		wantErr  string
	}{
		{
			name:  "not found is etcd's lease-not-found",
			err:   domain.ErrLeaseNotFound,
			errIs: rpctypes.ErrGRPCLeaseNotFound,
		},
		{
			name:  "wrapped not found is etcd's lease-not-found",
			err:   fmt.Errorf("get lease: %w", domain.ErrLeaseNotFound),
			errIs: rpctypes.ErrGRPCLeaseNotFound,
		},
		{
			name:  "expired is etcd's lease-not-found",
			err:   domain.ErrLeaseExpired,
			errIs: rpctypes.ErrGRPCLeaseNotFound,
		},
		{
			name:  "exists is etcd's lease-exist",
			err:   domain.ErrLeaseExists,
			errIs: rpctypes.ErrGRPCLeaseExist,
		},
		{
			name:     "invalid ttl stays an Elara-specific out-of-range",
			err:      domain.ErrLeaseTTLInvalid,
			wantCode: codes.OutOfRange,
			wantErr:  "etcdserver: invalid lease TTL",
		},
		{
			name:     "anything else is internal",
			err:      errors.New("disk full"),
			wantCode: codes.Internal,
			wantErr:  "lease operation failed: disk full",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := toLeaseStatus(t.Context(), tt.err, 7)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			st := status.Convert(err)
			assert.Equal(t, tt.wantCode, st.Code())
			assert.Equal(t, tt.wantErr, st.Message())
		})
	}
}
