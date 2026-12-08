package config

import (
	"bytes"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
)

const (
	// changelogKeySize is the byte size of a changelog key: main then sub.
	changelogKeySize = 2 * keyenc.RevisionSize
	// maxBoltKeySize is bbolt's limit on a key's size (bolt.MaxKeySize).
	maxBoltKeySize = 32768
)

// configKey encodes (namespace, path) as "<ns>\x00<path>" — the key shape used
// by the `meta` and `content` buckets.
func configKey(namespace, path string) []byte {
	return []byte(namespace + string(keyenc.Sep) + path)
}

// parseConfigKey is the inverse of configKey.
func parseConfigKey(key []byte) (string, string) {
	before, after, found := bytes.Cut(key, []byte{keyenc.Sep})
	if !found {
		return "", string(key)
	}

	return string(before), string(after)
}

// configKeyPrefix returns the prefix for scanning configs by namespace and
// path prefix in the `meta` / `content` buckets. Returns nil when namespace
// is empty (caller scans all keys and applies its own filtering).
func configKeyPrefix(namespace, pathPrefix string) []byte {
	if namespace == "" {
		return nil
	}

	return []byte(namespace + string(keyenc.Sep) + pathPrefix)
}

// historyKey encodes (namespace, path, revision) as the history bucket key.
func historyKey(namespace, path string, revision int64) []byte {
	prefix := keyenc.HistoryPrefix(namespace, path)

	return append(prefix, keyenc.RevisionBytes(revision)...)
}

// changelogKey encodes a revision as the `changelog` bucket key: main then sub,
// both big-endian, so a cursor walks changes in commit order and the changes of
// one revision in the order they were made.
func changelogKey(rev domain.Revision) []byte {
	b := make([]byte, 0, changelogKeySize)
	b = append(b, keyenc.RevisionBytes(rev.Main)...)

	return append(b, keyenc.RevisionBytes(rev.Sub)...)
}

// revisionRecordKey encodes (namespace, path, revision) as the `kv_revisions`
// bucket key: the key's history prefix, then main and sub big-endian, so one
// cursor pass over the prefix yields the key's records in revision order.
func revisionRecordKey(namespace, path string, rev domain.Revision) []byte {
	return append(keyenc.HistoryPrefix(namespace, path), changelogKey(rev)...)
}

// recordKeySize is the size of ref's revision record keys.
func recordKeySize(ref domain.KeyRef) int {
	return len(ref.Namespace) + len(ref.Path) + 2 + changelogKeySize
}

// isRevisionRecordOf reports whether k is a record key of the config whose
// history prefix is prefix. A longer path that starts with this one plus the
// separator shares the prefix, but its keys are longer.
func isRevisionRecordOf(k, prefix []byte) bool {
	return len(k) == len(prefix)+changelogKeySize && bytes.HasPrefix(k, prefix)
}

// parseChangelogKey is the inverse of changelogKey. It also reads the 8-byte
// keys written before sub-revisions existed: each of those revisions held a
// single change, so its sub is 0. Such a key sorts before any 16-byte key
// sharing its main, which keeps the bucket's order intact.
func parseChangelogKey(k []byte) domain.Revision {
	rev := domain.Revision{Main: keyenc.ParseRevision(k)}
	if len(k) >= changelogKeySize {
		rev.Sub = keyenc.ParseRevision(k[keyenc.RevisionSize:])
	}

	return rev
}
