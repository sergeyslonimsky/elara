package domain

import "time"

type EventType int

const (
	EventTypeCreated EventType = iota + 1
	EventTypeUpdated
	EventTypeDeleted
	// EventTypeLocked/EventTypeUnlocked fire for a single config being
	// locked/unlocked. EventTypeNamespaceLocked/EventTypeNamespaceUnlocked
	// (below) are the distinct namespace-scope variants — do not conflate
	// the two when asserting on or emitting lock/unlock events; both pairs
	// compile fine in either spot, so a mismatch fails silently.
	EventTypeLocked
	EventTypeUnlocked
	EventTypeNamespaceLocked
	EventTypeNamespaceUnlocked
)

func (e EventType) String() string {
	switch e {
	case EventTypeCreated:
		return "CREATED"
	case EventTypeUpdated:
		return "UPDATED"
	case EventTypeDeleted:
		return "DELETED"
	case EventTypeLocked:
		return "LOCKED"
	case EventTypeUnlocked:
		return "UNLOCKED"
	case EventTypeNamespaceLocked:
		return "NAMESPACE_LOCKED"
	case EventTypeNamespaceUnlocked:
		return "NAMESPACE_UNLOCKED"
	default:
		return "UNKNOWN"
	}
}

type WatchEvent struct {
	Type      EventType
	Path      string
	Namespace string
	Revision  int64 // mutation revision; for deletes where Config is nil, this is the delete revision
	Config    *Config
	Timestamp time.Time
	// KV is the key as this change left it, captured inside the write
	// transaction: the same state the revision record holds, lease included.
	// Set for Puts that come through the etcd write path; nil for deletes and
	// for events whose write path does not capture it, which fall back to
	// Config.
	KV *KVPair
	// PrevKV is the key as it was before this change, captured inside the
	// write transaction; nil when the change created the key, and for events
	// whose write path does not capture it.
	PrevKV *KVPair
}

// NewConfigWatchEvent builds the event announcing that cfg was written or had
// its lock toggled; the event carries cfg's revision.
func NewConfigWatchEvent(eventType EventType, cfg *Config) WatchEvent {
	return WatchEvent{
		Type:      eventType,
		Path:      cfg.Path,
		Namespace: cfg.Namespace,
		Revision:  cfg.Revision,
		Config:    cfg,
		Timestamp: time.Now(),
	}
}

// NewDeleteWatchEvent builds the event announcing that the config at
// namespace/path was deleted at revision.
func NewDeleteWatchEvent(path, namespace string, revision int64) WatchEvent {
	return WatchEvent{
		Type:      EventTypeDeleted,
		Path:      path,
		Namespace: namespace,
		Revision:  revision,
		Timestamp: time.Now(),
	}
}

type ChangelogEntry struct {
	Revision  int64
	Type      EventType
	Path      string
	Namespace string
	Version   int64
	Timestamp time.Time
}

type HistoryEntry struct {
	Revision    int64
	Content     string
	ContentHash string
	EventType   EventType
	Timestamp   time.Time
}

type ConfigDiff struct {
	FromRevision int64
	ToRevision   int64
	FromContent  string
	ToContent    string
	Diff         string
}
