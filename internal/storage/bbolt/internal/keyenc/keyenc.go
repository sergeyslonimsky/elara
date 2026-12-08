// Package keyenc holds the byte encodings that the bbolt store and several of
// its repositories write into keys and values: big-endian revisions and the
// NUL-separated (namespace, path) history prefix.
//
// They are persisted formats, so a change here changes what existing
// databases read.
package keyenc

import "encoding/binary"

const (
	// Sep separates the parts of a composite key.
	Sep = byte(0x00)
	// RevisionSize is the byte size of a big-endian revision.
	RevisionSize = 8
)

// RevisionBytes encodes rev as RevisionSize big-endian bytes, so revisions
// sort in numeric order as keys.
func RevisionBytes(rev int64) []byte {
	b := make([]byte, RevisionSize)
	binary.BigEndian.PutUint64(b, uint64(rev))

	return b
}

// ParseRevision is the inverse of RevisionBytes; it reads the first
// RevisionSize bytes and returns 0 when b is shorter.
func ParseRevision(b []byte) int64 {
	if len(b) < RevisionSize {
		return 0
	}

	return int64(binary.BigEndian.Uint64(b))
}

// HistoryPrefix encodes (namespace, path) as "<ns>\x00<path>\x00", the key
// prefix of a resource's rows in the history, lock_history and kv_revisions
// buckets. A namespace's own rows use the empty path.
func HistoryPrefix(namespace, path string) []byte {
	return []byte(namespace + string(Sep) + path + string(Sep))
}
