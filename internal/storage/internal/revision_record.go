package internal

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// A revision record is stored as a fixed binary header followed by the raw
// value, not as JSON: a record is written for every change, and JSON would
// base64-inflate each value by a third. The key and the record's own revision
// are not stored — the bucket key already holds both.
//
//	offset  size  field
//	0       1     format (RevisionRecordFormatV1)
//	1       1     flags (bit 0: tombstone)
//	2       8     version     (big-endian int64)
//	10      8     create_rev  (big-endian int64)
//	18      8     lease       (big-endian int64)
//	26      8     prev_main   (big-endian int64)
//	34      8     prev_sub    (big-endian int64)
//	42      …     value (absent for a tombstone)
//
// The leading format byte lets the layout evolve: a reader dispatches on it,
// and a format it does not know is an error rather than a misread.
const (
	RevisionRecordFormatV1 byte = 1

	revisionRecordFlagDeleted byte = 1 << 0

	recordOffFlags     = 1
	recordOffVersion   = 2
	recordOffCreateRev = 10
	recordOffLease     = 18
	recordOffPrevMain  = 26
	recordOffPrevSub   = 34
	recordHeaderSize   = 42

	// MaxRevisionRecordValueSize is the largest value a record can carry: the
	// encoded record must fit a bbolt value (at most math.MaxInt32 - 1 bytes),
	// which also keeps the header + value size computation from overflowing.
	MaxRevisionRecordValueSize = math.MaxInt32 - 1 - recordHeaderSize
)

var (
	ErrRevisionRecordTruncated     = errors.New("revision record truncated")
	ErrRevisionRecordUnknownFormat = errors.New("revision record format unknown")
	ErrRevisionRecordTooLarge      = errors.New("revision record value too large")
)

// MarshalRevisionRecord encodes rec in the current format. rec.Key and rec.Rev
// are not encoded; a tombstone's value is dropped. A value larger than
// MaxRevisionRecordValueSize is refused.
func MarshalRevisionRecord(rec domain.RevisionRecord) ([]byte, error) {
	var value []byte
	if !rec.Deleted {
		value = rec.Value
	}

	if len(value) > MaxRevisionRecordValueSize {
		return nil, fmt.Errorf("marshal revision record: %d bytes: %w", len(value), ErrRevisionRecordTooLarge)
	}

	b := make([]byte, recordHeaderSize, recordHeaderSize+len(value))
	b[0] = RevisionRecordFormatV1

	if rec.Deleted {
		b[recordOffFlags] = revisionRecordFlagDeleted
	}

	putInt64(b, recordOffVersion, rec.Version)
	putInt64(b, recordOffCreateRev, rec.CreateRev)
	putInt64(b, recordOffLease, rec.Lease)
	putInt64(b, recordOffPrevMain, rec.PrevRev.Main)
	putInt64(b, recordOffPrevSub, rec.PrevRev.Sub)

	return append(b, value...), nil
}

// UnmarshalRevisionRecord decodes data into rec, leaving rec.Key and rec.Rev
// untouched for the caller to fill from the bucket key. The value is copied, so
// rec stays valid after the transaction that read data ends.
func UnmarshalRevisionRecord(data []byte, rec *domain.RevisionRecord) error {
	if err := UnmarshalRevisionRecordMeta(data, rec); err != nil {
		return err
	}

	if !rec.Deleted {
		rec.Value = make([]byte, len(data)-recordHeaderSize)
		copy(rec.Value, data[recordHeaderSize:])
	}

	return nil
}

// UnmarshalRevisionRecordMeta decodes data into rec like UnmarshalRevisionRecord
// but leaves rec.Value nil, so a reader that needs no value pays no copy.
func UnmarshalRevisionRecordMeta(data []byte, rec *domain.RevisionRecord) error {
	if len(data) == 0 {
		return fmt.Errorf("unmarshal revision record: %w", ErrRevisionRecordTruncated)
	}

	if data[0] != RevisionRecordFormatV1 {
		return fmt.Errorf("unmarshal revision record: format %d: %w", data[0], ErrRevisionRecordUnknownFormat)
	}

	if len(data) < recordHeaderSize {
		return fmt.Errorf("unmarshal revision record: %w", ErrRevisionRecordTruncated)
	}

	rec.Deleted = data[recordOffFlags]&revisionRecordFlagDeleted != 0
	rec.Version = getInt64(data, recordOffVersion)
	rec.CreateRev = getInt64(data, recordOffCreateRev)
	rec.Lease = getInt64(data, recordOffLease)
	rec.PrevRev = domain.Revision{
		Main: getInt64(data, recordOffPrevMain),
		Sub:  getInt64(data, recordOffPrevSub),
	}
	rec.Value = nil

	return nil
}

func putInt64(b []byte, off int, v int64) {
	binary.BigEndian.PutUint64(b[off:], uint64(v))
}

func getInt64(b []byte, off int) int64 {
	return int64(binary.BigEndian.Uint64(b[off:]))
}
