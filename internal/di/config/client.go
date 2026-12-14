package config

import (
	"errors"
	"fmt"
	"time"

	coreconfig "github.com/eidon-go/core/config"
	coregrpc "github.com/eidon-go/core/contrib/grpc"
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
	// StreamRecheckInterval is how often an open Watch, LeaseKeepAlive or
	// Snapshot stream authenticates its credential again, which bounds how
	// long it outlives a revoked or expired one.
	StreamRecheckInterval time.Duration
}

const (
	defaultPATTTL    = 30 * 24 * time.Hour  // one month
	defaultPATMaxTTL = 365 * 24 * time.Hour // one year

	defaultStreamRecheckInterval = 5 * time.Second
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

func newClientConfig(cfg *coreconfig.Config) Client {
	port := coreconfig.GetOrDefault(cfg, "client.etcd.port", defaultGRPCPort)

	return Client{
		EtcdServer: coregrpc.Config{
			Addr: ":" + port,
		},
		EtcdAdvertiseURLs: etcdAdvertiseURLs(coreconfig.Get[string](cfg, "client.etcd.advertise_urls"), port),
		Auth: ClientAuth{
			Enabled: coreconfig.Get[bool](cfg, "client.auth.enabled"),
			PAT: PATConfig{
				DefaultTTL: durOrDefault(
					coreconfig.Get[time.Duration](cfg, "client.auth.pat.default_ttl"),
					defaultPATTTL,
				),
				MaxTTL: durOrDefault(
					coreconfig.Get[time.Duration](cfg, "client.auth.pat.max_ttl"),
					defaultPATMaxTTL,
				),
			},
			StreamRecheckInterval: durOrDefault(
				coreconfig.Get[time.Duration](cfg, "client.auth.stream_recheck_interval"),
				defaultStreamRecheckInterval,
			),
		},
		History: ClientHistory{
			MaxRecords: intOrDefault(
				coreconfig.Get[int](cfg, "client.history.max_records"),
				defaultClientHistoryMaxRecords,
			),
			MaxAge: durOrDefault(
				coreconfig.Get[time.Duration](cfg, "client.history.max_age"),
				defaultClientHistoryMaxAge,
			),
		},
		RecentEvents: ClientRecentEvents{
			Capacity: intOrDefault(
				coreconfig.Get[int](cfg, "client.recent_events.capacity"),
				defaultClientRecentEventsCap,
			),
		},
	}
}
