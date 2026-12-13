// Package ownerindex is the owner → child secondary index the storage
// repositories keep beside a primary bucket: the PATs of a user, the events of
// a PAT, the sessions and session events of a user.
//
// An entry is the key <owner> 0x00 <child> with an empty value. The layout is
// persisted; changing it would orphan every index already on disk.
package ownerindex

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// Index is one owner → child index bucket.
type Index struct {
	Bucket string
}

// Key returns the index key of child under owner.
func Key(owner, child string) []byte {
	return append(prefix(owner), child...)
}

// Add records child under owner.
func (i Index) Add(q bbolt.Querier, owner, child string) error {
	if err := q.Bucket(i.Bucket).Put(Key(owner, child), nil); err != nil {
		return fmt.Errorf("index %s: %w", i.Bucket, err)
	}

	return nil
}

// Remove drops child's entry under owner. An absent entry is not an error.
func (i Index) Remove(q bbolt.Querier, owner, child string) error {
	if err := q.Bucket(i.Bucket).Delete(Key(owner, child)); err != nil {
		return fmt.Errorf("index %s: %w", i.Bucket, err)
	}

	return nil
}

// Children returns the child IDs recorded under owner, in key order.
//
// It walks the bucket with ForEach rather than seeking a cursor: outside a
// transaction the querier's bucket has no cursor support, and the
// repositories read these lists both inside and outside one.
func (i Index) Children(q bbolt.Querier, owner string) ([]string, error) {
	p := prefix(owner)

	var ids []string

	err := q.Bucket(i.Bucket).ForEach(func(k, _ []byte) error {
		if len(k) > len(p) && bytes.HasPrefix(k, p) {
			ids = append(ids, string(k[len(p):]))
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan index %s: %w", i.Bucket, err)
	}

	return ids, nil
}

// Load returns the records of owner's children, read from bucket, in key
// order. A child whose record is gone (an orphaned index entry) is skipped.
//
// The record type is chosen per call: one index type serves PATs, PAT events,
// sessions and session events.
func (i Index) Load[M any](q bbolt.Querier, owner, bucket string) ([]M, error) {
	ids, err := i.Children(q, owner)
	if err != nil {
		return nil, err
	}

	out := make([]M, 0, len(ids))

	for _, id := range ids {
		m, err := bbolt.Get[M](q, bucket, []byte(id))
		if errors.Is(err, bbolt.ErrNotFound) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("get %s: %w", id, err)
		}

		out = append(out, m)
	}

	return out, nil
}

func prefix(owner string) []byte {
	return []byte(owner + string(keyenc.Sep))
}
