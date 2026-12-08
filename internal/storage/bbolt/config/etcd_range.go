package config

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/keyenc"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// The meta bucket orders keys as namespace + 0x00 + path, which is not etcd's
// order on "/{namespace}{path}": in storage a namespace sorts before every
// namespace it is a prefix of ("ns" before "ns-x"), while in etcd order
// "/ns-x/…" sorts before "/ns/…" because '-' sorts below '/'. Within one
// namespace the two orders agree, since both compare the paths byte by byte
// after the same prefix.
//
// walkRange therefore visits a range namespace by namespace, in the etcd order
// of the namespaces' key prefixes "/{ns}/", and within each namespace in path
// order. The keys it visits are exactly those kr.Contains, in etcd key order,
// whatever the range spans.

// errCorruptMetaKey reports a meta key without the namespace separator, which
// the namespace listing cannot step past.
var errCorruptMetaKey = errors.New("meta key without namespace separator")

// keyCursor is the part of a cursor walkRange moves with. Over the meta bucket
// it is a plain bbolt.Cursor; over kv_revisions it is a recordKeyCursor.
type keyCursor interface {
	First() (key, value []byte)
	Next() (key, value []byte)
	Seek(prefix []byte) (key, value []byte)
}

// rangeVisitor is called for each key walkRange visits, with the raw storage
// key and meta value. Returning stop ends the walk.
type rangeVisitor func(key, value []byte, ref domain.KeyRef) (stop bool, err error)

// walkRange visits the keys of kr in etcd key order. kr must be valid.
func walkRange(c keyCursor, kr domain.KeyRange, visit rangeVisitor) error {
	if kr.IsSingle() {
		ref := kr.Start()

		k, v := c.Seek(configKey(ref.Namespace, ref.Path))
		if k == nil || !bytes.Equal(k, configKey(ref.Namespace, ref.Path)) {
			return nil
		}

		_, err := visit(k, v, ref)

		return err
	}

	if ns, confined := kr.Namespace(); confined {
		_, err := walkNamespace(c, kr, ns, visit)

		return err
	}

	namespaces, err := namespacesInEtcdOrder(c)
	if err != nil {
		return err
	}

	for _, ns := range namespaces {
		if !namespaceMayIntersect(kr, ns) {
			continue
		}

		stop, err := walkNamespace(c, kr, ns, visit)
		if err != nil || stop {
			return err
		}
	}

	return nil
}

// walkNamespace visits the keys of namespace ns that kr contains. In the
// namespace holding kr's start it seeks to the start path; in any later one it
// starts at the first key. Either way every key from there on lies at or above
// kr's start, so the first key kr does not contain lies past kr's end — as do
// all keys after it, in this namespace and in every later one. The walk then
// stops altogether (stop == true): reading on would cost a scan of the rest of
// the namespace for nothing.
func walkNamespace(c keyCursor, kr domain.KeyRange, ns string, visit rangeVisitor) (bool, error) {
	fromPath := ""
	if start := kr.Start(); start.Namespace == ns {
		fromPath = start.Path
	}

	prefix := configKey(ns, "")

	for k, v := c.Seek(configKey(ns, fromPath)); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
		_, path := parseConfigKey(k)
		ref := domain.KeyRef{Namespace: ns, Path: path}

		if !kr.Contains(ref) {
			return true, nil
		}

		stop, err := visit(k, v, ref)
		if err != nil || stop {
			return stop, err
		}
	}

	return false, nil
}

// namespacesInEtcdOrder lists the namespaces that hold keys, ordered as their
// keys sort in etcd: by "/{ns}/". It jumps the cursor from one namespace to
// the next instead of reading every key: ns + 0x01 sorts after every key of ns
// and before the keys of any longer namespace.
func namespacesInEtcdOrder(c keyCursor) ([]string, error) {
	var namespaces []string

	for k, _ := c.First(); k != nil; {
		if bytes.IndexByte(k, keyenc.Sep) <= 0 {
			// A key without a namespace would seek to "\x01" and come back to
			// itself forever.
			return nil, fmt.Errorf("list namespaces: %w: %q", errCorruptMetaKey, k)
		}

		ns, _ := parseConfigKey(k)
		namespaces = append(namespaces, ns)

		k, _ = c.Seek([]byte(ns + "\x01"))
	}

	slices.SortFunc(namespaces, func(a, b string) int {
		return strings.Compare(a+"/", b+"/")
	})

	return namespaces, nil
}

// namespaceMayIntersect reports whether kr may hold a key of ns, so that a
// namespace it cannot is skipped without reading its keys. Every key of ns
// lies in ["/{ns}/", "/{ns}0"). If kr holds "/{ns}/", the lowest of them, they
// overlap. Otherwise kr starts above it — and then overlaps only by starting
// inside "/{ns}/", which decodes to ns — or ends at or below it. It may answer
// true for a range that holds no key of ns; walkNamespace filters every key
// anyway.
func namespaceMayIntersect(kr domain.KeyRange, ns string) bool {
	return kr.Contains(domain.KeyRef{Namespace: ns, Path: "/"}) || kr.Start().Namespace == ns
}

// walkRangeAtRevision calls emit with the pairs of kr as they were at main
// revision rev, in etcd key order, until emit returns true. Each key is
// answered by its last revision record at or before rev; a key whose record is
// a tombstone, or that has none yet, did not exist then and is skipped.
//
// It walks kv_revisions rather than meta, so keys deleted since rev are still
// found. Per key it costs two seeks — one to reach the key, one to land on its
// record at rev — whatever the length of the key's history.
//
// Keys too long for a record key have no records; their entries in
// kv_unrecorded are walked alongside and answer for them.
func walkRangeAtRevision(
	q bbolt.Querier,
	kr domain.KeyRange,
	rev int64,
	keysOnly bool,
	emit func(kv *domain.KVPair) bool,
) error {
	records := q.Bucket(bucketKVRevisions).Cursor()
	upper := domain.Revision{Main: rev, Sub: math.MaxInt64}

	return walkRange(revisionKeyCursor(q), kr, func(_, v []byte, ref domain.KeyRef) (bool, error) {
		var (
			rec *domain.RevisionRecord
			err error
		)

		// Only a kv_unrecorded entry comes with a value.
		if v != nil {
			rec, err = unrecordedAtRevision(v, ref, rev, !keysOnly)
		} else {
			rec, err = recordAtRevision(records, ref, upper, !keysOnly)
		}

		if err != nil {
			return true, err
		}

		if rec == nil || rec.Deleted {
			return false, nil
		}

		kv := &domain.KVPair{
			Namespace:      ref.Namespace,
			Path:           ref.Path,
			CreateRevision: rec.CreateRev,
			ModRevision:    rec.Rev.Main,
			Version:        rec.Version,
			Lease:          rec.Lease,
			Value:          rec.Value,
		}

		return emit(kv), nil
	})
}

// revisionKeyCursor lists every key with revision records, merged with the
// keys kv_unrecorded holds when it holds any. A store that holds records of a
// path with NUL (see sysKVNULPathsName) is listed by a scannedKeyCursor, since
// the seeks of a recordKeyCursor can skip such a path; every other store gets
// the recordKeyCursor.
//
//nolint:ireturn // the cursor depends on what the store holds; walkRange takes any keyCursor
func revisionKeyCursor(q bbolt.Querier) keyCursor {
	var recorded keyCursor = &recordKeyCursor{c: q.Bucket(bucketKVRevisions).Cursor()}
	if q.Bucket(bucketSys).Get([]byte(sysKVNULPathsName)) != nil {
		recorded = newScannedKeyCursor(q.Bucket(bucketKVRevisions).Cursor())
	}

	unrecorded := q.Bucket(bucketKVUnrecorded).Cursor()
	if k, _ := unrecorded.First(); k == nil {
		return recorded
	}

	return &mergedKeyCursor{a: recorded, b: unrecorded}
}

// recordAtRevision returns ref's last record at or before upper, or nil when
// the key has none that old. withValue false leaves the record's Value nil, so
// a keys-only read copies no value.
func recordAtRevision(
	c bbolt.Cursor,
	ref domain.KeyRef,
	upper domain.Revision,
	withValue bool,
) (*domain.RevisionRecord, error) {
	prefix := keyenc.HistoryPrefix(ref.Namespace, ref.Path)

	var rec *domain.RevisionRecord

	err := walkRecordsBackward(c, prefix, upper, func(k, v []byte) (bool, error) {
		decoded, err := decodeRecord(k, v, prefix, ref, withValue)
		if err != nil {
			return true, err
		}

		rec = decoded

		return true, nil
	})
	if err != nil {
		return nil, err
	}

	return rec, nil
}

// recordKeyCursor presents the kv_revisions bucket the way walkRange reads
// meta: one "<ns>\x00<path>" key per config that has records, in storage
// order, with no value. Next jumps past the current key's records with a single
// seek instead of stepping through them, so a long history is never read.
//
// The keys it returns are fresh copies, never slices of the database page:
// Next builds its seek key from the current one.
//
// Record keys do not sort exactly as config keys: a key's records are filed
// under key + "\x00" + revision, and so are the records of every path that
// extends the key with NUL. Next seeks to key + "\x00\x01", past every
// revision below 2^56 — all a store reaches — and onto the records of the next
// key, such an extension included unless its path continues with a second
// NUL: the records of "/a\x00\x00b" sort among those of "/a", and are skipped
// with them. Paths with NUL can only predate NUL being refused in paths, and
// a store holding records of one is listed by a scannedKeyCursor instead.
type recordKeyCursor struct {
	c   bbolt.Cursor
	cur []byte
}

// pastRevisionsByte follows a key and its NUL in a seek past all its records:
// it is the first byte of a big-endian revision of 2^56 or more.
const pastRevisionsByte = 0x01

func (rc *recordKeyCursor) First() ([]byte, []byte) { return rc.land(rc.c.First()) }

// Seek lands on the first config key at or above prefix. The record the raw
// seek reaches can belong to a key below prefix — "/a" when seeking
// "/a\x00", since its records are filed under "/a\x00…" — so such keys are
// stepped past.
func (rc *recordKeyCursor) Seek(prefix []byte) ([]byte, []byte) {
	k, v := rc.land(rc.c.Seek(prefix))
	for k != nil && bytes.Compare(k, prefix) < 0 {
		k, v = rc.Next()
	}

	return k, v
}

func (rc *recordKeyCursor) Next() ([]byte, []byte) {
	if rc.cur == nil {
		return nil, nil
	}

	// No record carries a revision of 2^56 or more, so the seek lands on the
	// first key after the current key's newest record: the records of a path
	// that extends it with NUL, or the next key.
	past := append(bytes.Clone(rc.cur), keyenc.Sep, pastRevisionsByte)

	return rc.land(rc.c.Seek(past))
}

// land turns the record key the cursor stopped at into its config key. A key
// too short to be a record ends the walk.
func (rc *recordKeyCursor) land(k, _ []byte) ([]byte, []byte) {
	if len(k) <= changelogKeySize {
		rc.cur = nil

		return nil, nil
	}

	rc.cur = bytes.Clone(k[:len(k)-changelogKeySize-1])

	return rc.cur, nil
}

// scannedKeyCursor lists the same keys as a recordKeyCursor, exactly, for
// any bytes in a path: it reads every record key once, cuts off the fixed
// separator and revision each ends with, and sorts what remains. Unlike the
// seeks of a recordKeyCursor this is right when the records of two keys
// interleave, at the cost of reading the whole bucket and holding one copy of
// every key per walk.
type scannedKeyCursor struct {
	keys [][]byte
	pos  int
}

func newScannedKeyCursor(c bbolt.Cursor) *scannedKeyCursor {
	var keys [][]byte

	for k, _ := c.First(); k != nil; k, _ = c.Next() {
		if len(k) <= changelogKeySize {
			continue
		}

		key := k[:len(k)-changelogKeySize-1]
		if n := len(keys); n > 0 && bytes.Equal(keys[n-1], key) {
			continue
		}

		keys = append(keys, bytes.Clone(key))
	}

	slices.SortFunc(keys, bytes.Compare)

	return &scannedKeyCursor{keys: slices.CompactFunc(keys, bytes.Equal)}
}

func (sc *scannedKeyCursor) First() ([]byte, []byte) { return sc.at(0) }

func (sc *scannedKeyCursor) Next() ([]byte, []byte) { return sc.at(sc.pos + 1) }

func (sc *scannedKeyCursor) Seek(prefix []byte) ([]byte, []byte) {
	i, _ := slices.BinarySearchFunc(sc.keys, prefix, bytes.Compare)

	return sc.at(i)
}

func (sc *scannedKeyCursor) at(i int) ([]byte, []byte) {
	sc.pos = min(i, len(sc.keys))
	if sc.pos >= len(sc.keys) {
		return nil, nil
	}

	return sc.keys[sc.pos], nil
}
