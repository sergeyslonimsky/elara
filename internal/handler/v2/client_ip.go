package v2

import (
	"net"
	"net/http"
	"strings"
)

// ClientIP returns the client address recorded on sessions, PATs and their
// audit events.
//
// Elara is meant to run behind an ingress or load balancer that sets
// X-Forwarded-For, so its first value wins when it is an IP address (an
// optional port is dropped). The header is trusted as is: Elara does not
// check which proxy set it. Without a usable header the address of the TCP
// peer is used, without its port.
func ClientIP(header http.Header, peerAddr string) string {
	if xff := header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := parseIP(strings.TrimSpace(first)); ip != "" {
			return ip
		}
	}

	return hostOnly(peerAddr)
}

// parseIP returns addr without its port when it is an IP address, with or
// without a port, and "" otherwise.
func parseIP(addr string) string {
	ip := net.ParseIP(hostOnly(addr))
	if ip == nil {
		return ""
	}

	return ip.String()
}

// hostOnly strips the port from addr; an address without one is returned as
// is.
func hostOnly(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}

	return host
}
