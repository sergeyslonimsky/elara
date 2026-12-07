package pat

import (
	"bytes"

	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const (
	bucketPATs                = "pats"
	bucketPATsByHash          = "pats_by_hash"
	bucketPATsByUser          = "pats_by_user"
	bucketPATEvents           = "pat_events"
	bucketPATEventsByPAT      = "pat_events_by_pat"
	keySep               byte = 0x00
)

// byOwnerKey returns <ownerID> + keySep + <childID>, the composite key of the
// by-user and by-PAT indexes.
func byOwnerKey(ownerID, childID string) []byte {
	return append(byOwnerPrefix(ownerID), []byte(childID)...)
}

func byOwnerPrefix(ownerID string) []byte {
	return []byte(ownerID + string(keySep))
}

// childIDs returns the child IDs stored under ownerID in an index bucket, in
// key order. It walks the bucket with ForEach rather than seeking a cursor:
// outside a transaction the querier's bucket has no cursor support, and
// lists are read both inside and outside one.
func childIDs(idx bbolt.Bucket, ownerID string) ([]string, error) {
	prefix := byOwnerPrefix(ownerID)

	var ids []string

	err := idx.ForEach(func(k, _ []byte) error {
		if len(k) > len(prefix) && bytes.HasPrefix(k, prefix) {
			ids = append(ids, string(k[len(prefix):]))
		}

		return nil
	})

	return ids, err
}
