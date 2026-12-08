package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/core/di"
	coregrpc "github.com/sergeyslonimsky/core/grpc"
)

type Client struct {
	EtcdServer coregrpc.Config
	// EtcdAdvertiseURLs are the client URLs the etcd port reports for itself
	// (Cluster.MemberList). clientv3 with endpoint auto-sync replaces its
	// endpoints with them, so they must be how clients reach the server.
	EtcdAdvertiseURLs []string
	Auth              ClientAuth
	History           ClientHistory
	RecentEvents      ClientRecentEvents
}

type ClientHistory struct {
	MaxRecords int
	MaxAge     time.Duration
}

type ClientRecentEvents struct {
	Capacity int
}

type ClientAuth struct {
	Enabled bool
	PAT     PATConfig
}

const (
	defaultPATTTL    = 30 * 24 * time.Hour  // one month
	defaultPATMaxTTL = 365 * 24 * time.Hour // one year
)

// PATConfig bounds the lifetime of users' personal access tokens. Expiry is
// mandatory: a PAT issued without one gets DefaultTTL, and none may outlive
// MaxTTL. The same limits apply to every owner, superadmins included.
type PATConfig struct {
	DefaultTTL time.Duration
	MaxTTL     time.Duration
}

// ErrPATDefaultTTLAboveMax is returned at startup when the default PAT
// lifetime exceeds the maximum, which would make every PAT issued without an
// explicit expiry invalid.
var ErrPATDefaultTTLAboveMax = errors.New("client.auth.pat.default_ttl exceeds client.auth.pat.max_ttl")

func (c PATConfig) validate() error {
	if c.DefaultTTL > c.MaxTTL {
		return fmt.Errorf("%w (%s > %s)", ErrPATDefaultTTLAboveMax, c.DefaultTTL, c.MaxTTL)
	}

	return nil
}

func newClientConfig(cfg *di.Config) Client {
	port := di.GetOrDefault(cfg, "client.etcd.port", defaultGRPCPort)

	return Client{
		EtcdServer: coregrpc.Config{
			Port: port,
		},
		EtcdAdvertiseURLs: etcdAdvertiseURLs(di.Get[string](cfg, "client.etcd.advertise_urls"), port),
		Auth: ClientAuth{
			Enabled: di.Get[bool](cfg, "client.auth.enabled"),
			PAT: PATConfig{
				DefaultTTL: durOrDefault(di.Get[time.Duration](cfg, "client.auth.pat.default_ttl"), defaultPATTTL),
				MaxTTL:     durOrDefault(di.Get[time.Duration](cfg, "client.auth.pat.max_ttl"), defaultPATMaxTTL),
			},
		},
		History: ClientHistory{
			MaxRecords: intOrDefault(
				di.Get[int](cfg, "client.history.max_records"),
				defaultClientHistoryMaxRecords,
			),
			MaxAge: durOrDefault(
				di.Get[time.Duration](cfg, "client.history.max_age"),
				defaultClientHistoryMaxAge,
			),
		},
		RecentEvents: ClientRecentEvents{
			Capacity: intOrDefault(
				di.Get[int](cfg, "client.recent_events.capacity"),
				defaultClientRecentEventsCap,
			),
		},
	}
}
