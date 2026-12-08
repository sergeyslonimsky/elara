package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

// ErrInvalidAdvertiseURL is returned at startup for a client.etcd.advertise_urls
// entry that is not an absolute http(s) URL with a host.
var ErrInvalidAdvertiseURL = errors.New("invalid client.etcd.advertise_urls entry")

// etcdAdvertiseURLs parses the comma-separated advertise list. Unset, it
// derives one URL from this machine's host name and the etcd port: the port
// listens on every interface, so "localhost" would be right only for a
// client on the same host — and a clientv3 with endpoint auto-sync elsewhere
// would switch to it and lose the connection. Behind a load balancer or a
// Kubernetes Service the host name is not the address clients use; set the
// list explicitly there (the Helm chart does).
func etcdAdvertiseURLs(raw, port string) []string {
	var urls []string

	for u := range strings.SplitSeq(raw, ",") {
		if u = strings.TrimSpace(u); u != "" {
			urls = append(urls, u)
		}
	}

	if len(urls) > 0 {
		return urls
	}

	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "localhost"
	}

	return []string{"http://" + net.JoinHostPort(host, port)}
}

// validateAdvertiseURLs rejects an entry clients could not dial.
func (c Client) validateAdvertiseURLs() error {
	for _, raw := range c.EtcdAdvertiseURLs {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%w: %q", ErrInvalidAdvertiseURL, raw)
		}
	}

	return nil
}
