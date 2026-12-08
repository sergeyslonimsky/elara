// Package lockhistory owns the lock audit trail that the namespace and config
// repositories both write: one row per lock or unlock in lock_history, keyed
// by the resource, and one in lock_changelog, keyed by a sequence shared by
// every resource.
//
// On disk:
//
//	lock_history    "<ns>\x00<path>\x00" + seq  → internal.LockHistoryEntry (JSON)
//	lock_changelog  seq                         → internal.ChangelogEntry (JSON)
//	sys             "lock_event_seq"            → the last seq handed out
//
// seq is 8 big-endian bytes; a namespace's own events use the empty path.
package lockhistory

import (
	"bytes"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const (
	// BucketHistory holds each resource's lock events.
	BucketHistory = "lock_history"
	// BucketChangelog holds every lock event in sequence order.
	BucketChangelog = "lock_changelog"

	bucketSys = "sys"
	seqKey    = "lock_event_seq"
)

// Write records a lock event of the resource (namespace, path) in both lock
// buckets under the next sequence number. It must run in the write tx that
// changes the lock state, so the event and the state land together.
func Write(q bbolt.Querier, namespace, path string, eventType domain.EventType) error {
	seq, err := nextSeq(q)
	if err != nil {
		return err
	}

	now := time.Now()

	entry := internal.LockHistoryEntry{
		Type:      int(eventType),
		Timestamp: now,
	}

	histKey := append(keyenc.HistoryPrefix(namespace, path), keyenc.RevisionBytes(seq)...)
	if err := bbolt.Put(q, BucketHistory, histKey, entry); err != nil {
		return fmt.Errorf("put lock history: %w", err)
	}

	cl := internal.ChangelogEntry{
		Type:      int(eventType),
		Path:      path,
		Namespace: namespace,
		Timestamp: now,
	}
	if err := bbolt.Put(q, BucketChangelog, keyenc.RevisionBytes(seq), cl); err != nil {
		return fmt.Errorf("put lock changelog: %w", err)
	}

	return nil
}

// ConfigEvents returns the lock events of the config (namespace, path),
// oldest first. Rows that do not decode are skipped.
func ConfigEvents(q bbolt.Querier, namespace, path string) []*domain.HistoryEntry {
	return events(q, keyenc.HistoryPrefix(namespace, path), false)
}

// NamespaceEvents returns the lock events of the namespace itself, oldest
// first. Rows that do not decode are skipped.
func NamespaceEvents(q bbolt.Querier, namespace string) []*domain.HistoryEntry {
	return events(q, keyenc.HistoryPrefix(namespace, ""), true)
}

// events walks the rows under prefix. exact keeps only keys that are prefix
// plus a seq: a namespace's prefix "<ns>\x00\x00" is also the start of the
// keys of any config whose path begins with NUL.
func events(q bbolt.Querier, prefix []byte, exact bool) []*domain.HistoryEntry {
	codec := bbolt.JSONCodec[internal.LockHistoryEntry]{}

	var entries []*domain.HistoryEntry

	c := q.Bucket(BucketHistory).Cursor()
	for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
		if exact && len(k)-len(prefix) != keyenc.RevisionSize {
			continue
		}

		var lhe internal.LockHistoryEntry
		if err := codec.Unmarshal(v, &lhe); err != nil {
			continue
		}

		entries = append(entries, &domain.HistoryEntry{
			EventType: domain.EventType(lhe.Type),
			Timestamp: lhe.Timestamp,
		})
	}

	return entries
}

func nextSeq(q bbolt.Querier) (int64, error) {
	sys := q.Bucket(bucketSys)
	next := keyenc.ParseRevision(sys.Get([]byte(seqKey))) + 1

	if err := sys.Put([]byte(seqKey), keyenc.RevisionBytes(next)); err != nil {
		return 0, fmt.Errorf("update lock seq: %w", err)
	}

	return next, nil
}
