package config

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// A key written before checkRecordableKey refused it may be too long for its
// record keys to fit bbolt's key size limit, so it can have no revision
// records. The kv_unrecorded bucket answers reads at past revisions for such
// keys instead: its key is the meta key, its value the key's state.
//
//	offset  size  field
//	0       8     mod revision (main, big-endian)
//	8       8     deleted at (main, big-endian), 0 while the key exists
//	16      …     the state, encoded as a revision record
//
// The state cannot drift: a put to such a key is refused, so the state the
// migration found holds until the key is deleted. The delete stamps its
// revision on the entry rather than removing it, so a read at a revision
// before the delete still finds the key. Entries are never pruned: no key can
// join the index after the migration, short of a rollback to a release that
// still accepts such keys, so it stays as small as the legacy keys that
// started it.
const (
	unrecordedOffDeleted = keyenc.RevisionSize
	unrecordedHeaderSize = 2 * keyenc.RevisionSize
)

// putUnrecorded indexes rec, the current state of a key too long for a record
// key, as live.
func putUnrecorded(idx bbolt.Bucket, rec domain.RevisionRecord) error {
	state, err := internal.MarshalRevisionRecord(rec)
	if err != nil {
		return fmt.Errorf("put unrecorded key: %w", err)
	}

	v := make([]byte, unrecordedHeaderSize, unrecordedHeaderSize+len(state))
	binary.BigEndian.PutUint64(v, uint64(rec.Rev.Main))

	if err := idx.Put(configKey(rec.Key.Namespace, rec.Key.Path), append(v, state...)); err != nil {
		return fmt.Errorf("put unrecorded key: %w", err)
	}

	return nil
}

// markUnrecordedDeleted stamps main revision rev as the deletion of ref on its
// index entry. A key without an entry is left alone.
func markUnrecordedDeleted(q bbolt.Querier, ref domain.KeyRef, rev int64) error {
	idx := q.Bucket(bucketKVUnrecorded)
	key := configKey(ref.Namespace, ref.Path)

	v := idx.Get(key)
	if v == nil {
		return nil
	}

	if len(v) < unrecordedHeaderSize {
		return fmt.Errorf("unrecorded key %q: %w", key, internal.ErrRevisionRecordTruncated)
	}

	stamped := bytes.Clone(v)
	binary.BigEndian.PutUint64(stamped[unrecordedOffDeleted:], uint64(rev))

	if err := idx.Put(key, stamped); err != nil {
		return fmt.Errorf("mark unrecorded key deleted: %w", err)
	}

	return nil
}

// unrecordedAtRevision returns the state the index entry v of ref describes at
// main revision rev, or nil when the key did not exist then. withValue false
// leaves the record's Value nil without copying it.
func unrecordedAtRevision(v []byte, ref domain.KeyRef, rev int64, withValue bool) (*domain.RevisionRecord, error) {
	if len(v) < unrecordedHeaderSize {
		return nil, fmt.Errorf("unrecorded key %q: %w", domain.EncodeKey(ref), internal.ErrRevisionRecordTruncated)
	}

	modRev := keyenc.ParseRevision(v)
	deletedAt := keyenc.ParseRevision(v[unrecordedOffDeleted:])

	if rev < modRev || (deletedAt != 0 && rev >= deletedAt) {
		return nil, nil //nolint:nilnil // the key did not exist at rev
	}

	rec := &domain.RevisionRecord{Key: ref, Rev: domain.Revision{Main: modRev}}

	unmarshal := internal.UnmarshalRevisionRecordMeta
	if withValue {
		unmarshal = internal.UnmarshalRevisionRecord
	}

	if err := unmarshal(v[unrecordedHeaderSize:], rec); err != nil {
		return nil, fmt.Errorf("unrecorded key %q: %w", domain.EncodeKey(ref), err)
	}

	return rec, nil
}

// clearUnrecorded empties the index.
func clearUnrecorded(q bbolt.Querier) error {
	idx := q.Bucket(bucketKVUnrecorded)

	var keys [][]byte

	c := idx.Cursor()
	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		keys = append(keys, bytes.Clone(k))
	}

	for _, k := range keys {
		if err := idx.Delete(k); err != nil {
			return fmt.Errorf("clear unrecorded keys: %w", err)
		}
	}

	return nil
}

// countUnrecorded counts the indexed keys that still exist.
func countUnrecorded(q bbolt.Querier) int {
	var n int

	c := q.Bucket(bucketKVUnrecorded).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		if len(v) >= unrecordedHeaderSize && keyenc.ParseRevision(v[unrecordedOffDeleted:]) == 0 {
			n++
		}
	}

	return n
}

// mergedKeyCursor walks two keyCursors as one, in key order. A key both hold
// is returned once, with a's value.
type mergedKeyCursor struct {
	a, b   keyCursor
	ka, va []byte
	kb, vb []byte
}

func (m *mergedKeyCursor) First() ([]byte, []byte) {
	m.ka, m.va = m.a.First()
	m.kb, m.vb = m.b.First()

	return m.head()
}

func (m *mergedKeyCursor) Seek(prefix []byte) ([]byte, []byte) {
	m.ka, m.va = m.a.Seek(prefix)
	m.kb, m.vb = m.b.Seek(prefix)

	return m.head()
}

func (m *mergedKeyCursor) Next() ([]byte, []byte) {
	cmp := m.compare()
	if cmp <= 0 && m.ka != nil {
		m.ka, m.va = m.a.Next()
	}

	if cmp >= 0 && m.kb != nil {
		m.kb, m.vb = m.b.Next()
	}

	return m.head()
}

func (m *mergedKeyCursor) head() ([]byte, []byte) {
	if m.compare() <= 0 {
		return m.ka, m.va
	}

	return m.kb, m.vb
}

// compare orders the two cursors' current keys; an exhausted cursor sorts
// last.
func (m *mergedKeyCursor) compare() int {
	switch {
	case m.ka == nil && m.kb == nil:
		return 0
	case m.kb == nil:
		return -1
	case m.ka == nil:
		return 1
	}

	return bytes.Compare(m.ka, m.kb)
}
