// Package grpcpeer reads the remote address of a gRPC call, for the audit
// fields of the credentials presented on the etcd port.
package grpcpeer

import (
	"context"
	"net"

	"google.golang.org/grpc/peer"
)

// Addr is the caller's address as gRPC reports it (host:port), or "" when the
// context carries no peer or the peer has no address.
func Addr(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return ""
	}

	return p.Addr.String()
}

// Host is the caller's address without the port. An address that does not
// split into host and port is returned as is.
func Host(ctx context.Context) string {
	addr := Addr(ctx)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}

	return addr
}
