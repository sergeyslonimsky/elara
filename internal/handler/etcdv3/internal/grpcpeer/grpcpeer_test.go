package grpcpeer_test

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/peer"

	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3/internal/grpcpeer"
)

func TestAddrAndHost(t *testing.T) {
	t.Parallel()

	withAddr := func(addr net.Addr) func(context.Context) context.Context {
		return func(ctx context.Context) context.Context {
			return peer.NewContext(ctx, &peer.Peer{Addr: addr})
		}
	}

	tests := []struct {
		name     string
		buildCtx func(context.Context) context.Context
		wantAddr string
		wantHost string
	}{
		{
			name:     "no peer",
			buildCtx: func(ctx context.Context) context.Context { return ctx },
			wantAddr: "",
			wantHost: "",
		},
		{
			name:     "peer without an address",
			buildCtx: withAddr(nil),
			wantAddr: "",
			wantHost: "",
		},
		{
			name:     "ipv4 host and port",
			buildCtx: withAddr(&net.TCPAddr{IP: net.ParseIP("10.0.0.5"), Port: 1234}),
			wantAddr: "10.0.0.5:1234",
			wantHost: "10.0.0.5",
		},
		{
			name:     "ipv6 host and port",
			buildCtx: withAddr(&net.TCPAddr{IP: net.ParseIP("::1"), Port: 2379}),
			wantAddr: "[::1]:2379",
			wantHost: "::1",
		},
		{
			name:     "address without a port is returned as is",
			buildCtx: withAddr(&net.UnixAddr{Name: "/run/elara.sock", Net: "unix"}),
			wantAddr: "/run/elara.sock",
			wantHost: "/run/elara.sock",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := tt.buildCtx(t.Context())

			assert.Equal(t, tt.wantAddr, grpcpeer.Addr(ctx))
			assert.Equal(t, tt.wantHost, grpcpeer.Host(ctx))
		})
	}
}
