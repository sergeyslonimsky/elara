//go:build integration

// Error conformance against a real clientv3. clientv3 turns a server error into
// a typed error (rpctypes.ErrPermissionDenied, ErrLeaseNotFound, …) only when
// the status message is etcd's exact canonical one, and clients branch on those
// typed errors with errors.Is. These tests pin that the typed errors survive
// the round trip.
package etcdv3_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	itest "github.com/sergeyslonimsky/elara/test/integration"
)

func TestIntegration_EtcdErrors_Auth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		scoped bool // true: authenticate with a writer token scoped to "prod"
		call   func(context.Context, *clientv3.Client) error
		errIs  error
	}{
		{
			name:   "scoped token reading another namespace",
			scoped: true,
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.Get(ctx, "/staging/api.json")

				return err
			},
			errIs: rpctypes.ErrPermissionDenied,
		},
		{
			name:   "scoped token writing another namespace",
			scoped: true,
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.Put(ctx, "/staging/api.json", `{"v":1}`)

				return err
			},
			errIs: rpctypes.ErrPermissionDenied,
		},
		{
			name:   "scoped token deleting another namespace",
			scoped: true,
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.Delete(ctx, "/staging/api.json")

				return err
			},
			errIs: rpctypes.ErrPermissionDenied,
		},
		{
			name:   "scoped token ranging across namespaces",
			scoped: true,
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.Get(ctx, "/prod/", clientv3.WithRange("/staging/z"))

				return err
			},
			errIs: rpctypes.ErrPermissionDenied,
		},
		{
			name:   "scoped token watching another namespace",
			scoped: true,
			call: func(ctx context.Context, cli *clientv3.Client) error {
				ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()

				for resp := range cli.Watch(ctx, "/staging/api.json") {
					return resp.Err()
				}

				return nil
			},
			errIs: rpctypes.ErrPermissionDenied,
		},
		{
			name: "no credentials at all",
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.Get(ctx, "/prod/api.json")

				return err
			},
			errIs: rpctypes.ErrUserEmpty,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			addr := s.StartEtcdWithAuth(t)

			cfg := clientv3.Config{Endpoints: []string{addr}}
			if tt.scoped {
				_, raw := seedProdToken(t, s)
				cfg.Token = raw
			}

			cli, err := newAuthClient(t, cfg)
			require.NoError(t, err)

			err = tt.call(t.Context(), cli)
			require.ErrorIs(t, err, tt.errIs)
		})
	}
}

func TestIntegration_EtcdErrors_KVAndLease(t *testing.T) {
	t.Parallel()

	const unknownLease = clientv3.LeaseID(0x7e57)

	tests := []struct {
		name  string
		call  func(context.Context, *clientv3.Client) error
		errIs error
	}{
		{
			name: "put with an empty key",
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.Put(ctx, "", "v")

				return err
			},
			errIs: rpctypes.ErrEmptyKey,
		},
		{
			name: "revoking an unknown lease",
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.Revoke(ctx, unknownLease)

				return err
			},
			errIs: rpctypes.ErrLeaseNotFound,
		},
		// TimeToLive of an unknown lease is deliberately absent: like etcd, the
		// server answers it with TTL -1 and no error.
		{
			name: "keep-alive-once of an unknown lease",
			call: func(ctx context.Context, cli *clientv3.Client) error {
				_, err := cli.KeepAliveOnce(ctx, unknownLease)

				return err
			},
			errIs: rpctypes.ErrLeaseNotFound,
		},
		{
			// clientv3.Grant cannot pick an ID, so go through the raw Lease
			// client and map the status with rpctypes.Error — the same
			// conversion clientv3 applies to every response.
			name: "granting a lease ID that is already taken",
			call: func(ctx context.Context, cli *clientv3.Client) error {
				lc := etcdserverpb.NewLeaseClient(cli.ActiveConnection())
				req := &etcdserverpb.LeaseGrantRequest{ID: 0x1d, TTL: 60}

				if _, err := lc.LeaseGrant(ctx, req); err != nil {
					return err
				}

				_, err := lc.LeaseGrant(ctx, req)

				return rpctypes.Error(err)
			},
			errIs: rpctypes.ErrLeaseExist,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := itest.New(t)
			cli := s.StartEtcd(t)

			err := tt.call(t.Context(), cli)
			require.ErrorIs(t, err, tt.errIs)
		})
	}
}
