// Package sweep walks a primary bucket in key order in bounded steps, so a
// purge can give each step its own write transaction and resume after the key
// where the previous step stopped.
package sweep

import (
	"fmt"

	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// Step decodes up to limit records of bucket that follow the key after — from
// the first key when after is empty — and returns those match accepts, along
// with the last key examined. That key is empty once the walk has reached the
// end of the bucket, and a limit below one ends the walk at once.
//
// q must carry a transaction: outside one the bucket has no cursor and the walk
// would end immediately. The records are decoded copies, so the caller may
// delete them once Step returns; deleting while the cursor is live would move
// it.
func Step[M any](
	q bbolt.Querier,
	bucket, after string,
	limit int,
	match func(M) bool,
) ([]M, string, error) {
	if limit < 1 {
		return nil, "", nil
	}

	codec := bbolt.JSONCodec[M]{}
	c := q.Bucket(bucket).Cursor()

	var (
		matched  []M
		last     string
		examined int
	)

	k, v := seekAfter(c, after)

	for ; k != nil && examined < limit; k, v = c.Next() {
		var m M
		if err := codec.Unmarshal(v, &m); err != nil {
			return nil, "", fmt.Errorf("decode %s %q: %w", bucket, k, err)
		}

		if match(m) {
			matched = append(matched, m)
		}

		last = string(k)
		examined++
	}

	if k == nil {
		last = ""
	}

	return matched, last, nil
}

// seekAfter positions c on the first key strictly after after. The key itself
// may be gone by now — the previous step may have deleted it — so Seek, which
// lands on the next key in that case, is checked rather than trusted.
func seekAfter(c bbolt.Cursor, after string) ([]byte, []byte) {
	if after == "" {
		return c.First()
	}

	k, v := c.Seek([]byte(after))
	if k != nil && string(k) == after {
		return c.Next()
	}

	return k, v
}
