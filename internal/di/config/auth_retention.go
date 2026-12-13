package config

import (
	"time"

	coreconfig "github.com/eidon-go/core/config"
)

const (
	// defaultAuthRetentionSessions keeps an ended session listable for a month,
	// long enough to answer "where was I logged in" after the fact.
	defaultAuthRetentionSessions = 30 * 24 * time.Hour

	// defaultAuthRetentionEvents keeps the session and PAT audit trail for a
	// quarter.
	defaultAuthRetentionEvents = 90 * 24 * time.Hour

	// defaultAuthRetentionInterval is how often the retention is applied. Rows
	// only need to stay roughly bounded, so an hourly pass is plenty.
	defaultAuthRetentionInterval = time.Hour

	// defaultAuthRetentionBatch caps the rows one write transaction examines,
	// so a large backlog cannot hold the single bbolt writer for long.
	defaultAuthRetentionBatch = 1000
)

// AuthRetention bounds the sessions and auth events kept in the database.
type AuthRetention struct {
	// Sessions is how long a session is kept after it expired or was revoked.
	// Zero keeps ended sessions forever.
	Sessions time.Duration
	// Events is how long session and PAT events are kept. Zero keeps them
	// forever.
	Events   time.Duration
	Interval time.Duration
	Batch    int
}

// newAuthRetentionConfig reads the retention. The two windows are not
// durOrDefault: zero is meaningful there (keep forever), so only an absent key
// takes the default.
func newAuthRetentionConfig(cfg *coreconfig.Config) AuthRetention {
	return AuthRetention{
		Sessions: max(
			coreconfig.GetOrDefault(cfg, "auth.retention.sessions", defaultAuthRetentionSessions),
			0,
		),
		Events: max(
			coreconfig.GetOrDefault(cfg, "auth.retention.events", defaultAuthRetentionEvents),
			0,
		),
		Interval: durOrDefault(
			coreconfig.Get[time.Duration](cfg, "auth.retention.interval"),
			defaultAuthRetentionInterval,
		),
		Batch: intOrDefault(
			coreconfig.Get[int](cfg, "auth.retention.batch"),
			defaultAuthRetentionBatch,
		),
	}
}
