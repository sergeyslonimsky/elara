package domain

import (
	"bytes"
	"strings"
)

// namespacePrefixEndPath is the path that, paired with a namespace, bounds a
// range right after the last path of that namespace: '0' is the byte that
// follows '/', so "/{ns}0" is the etcd prefix end of "/{ns}/".
const namespacePrefixEndPath = "0"

// EncodeKey encodes ref into the etcd key "/{namespace}{path}". A path that
// does not start with "/" gets one, so an empty path addresses the namespace
// root "/{namespace}/".
func EncodeKey(ref KeyRef) []byte {
	path := ref.Path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	key := make([]byte, 0, 1+len(ref.Namespace)+len(path))
	key = append(key, '/')
	key = append(key, ref.Namespace...)
	key = append(key, path...)

	return key
}

// DecodeKey decodes an etcd key of the form "/{namespace}/{path}". The decoded
// path always starts with "/". It reports false for a key that does not start
// with "/" or whose namespace is empty.
//
// Examples:
//
//	/prod/foo.json             → namespace="prod",    path="/foo.json"
//	/prod/services/api.yaml    → namespace="prod",    path="/services/api.yaml"
//	/prod                      → namespace="prod",    path="/"
//	foo                        → false (missing leading /)
func DecodeKey(key []byte) (KeyRef, bool) {
	if len(key) == 0 || key[0] != '/' {
		return KeyRef{}, false
	}

	rest := key[1:]

	idx := bytes.IndexByte(rest, '/')
	if idx < 0 {
		if len(rest) == 0 {
			return KeyRef{}, false
		}

		return KeyRef{Namespace: string(rest), Path: "/"}, true
	}

	if idx == 0 {
		return KeyRef{}, false
	}

	return KeyRef{Namespace: string(rest[:idx]), Path: string(rest[idx:])}, true
}

// KeyRange is an etcd key range: a single key, the half-open interval
// [start, end), or every key from start on. It keeps etcd's raw byte bounds,
// because membership is defined by etcd's byte order on encoded keys, and
// derives the decoded namespace/path bounds from them on demand.
//
// The zero value is not a valid range; build one with ParseKeyRange or one of
// the constructors below.
type KeyRange struct {
	start []byte
	// end is nil for a single key and unboundedEnd for a range without an
	// upper bound.
	end []byte
}

// ParseKeyRange decodes an etcd (key, range_end) pair:
//   - an empty rangeEnd selects the single key at key;
//   - a rangeEnd of "\x00" selects every key >= key;
//   - otherwise the range is [key, rangeEnd).
//
// Bounds outside the encodable keyspace are accepted when they only widen the
// range to its edge, because every encoded key is "/" followed by a non-empty
// namespace. A non-empty start that sorts at or below "/" (the "\x00" clientv3
// sends for WithPrefix or WithFromKey on an empty key, or "/" itself) starts at
// the first key. An end whose first byte sorts above '/' (such as "0", the
// prefix end of "/") runs to the last key, like "\x00". So `etcdctl get /
// --prefix`, `get "" --prefix` and `get --from-key ""` all yield the full
// keyspace.
//
// An empty start with a non-empty rangeEnd stays invalid, as in etcd, which
// rejects it with "key is not provided". A single key and any other bound must
// decode with DecodeKey.
func ParseKeyRange(key, rangeEnd []byte) (KeyRange, bool) {
	if len(rangeEnd) == 0 {
		if _, ok := DecodeKey(key); !ok {
			return KeyRange{}, false
		}

		return KeyRange{start: key}, true
	}

	if !startsBeforeAllKeys(key) {
		if _, ok := DecodeKey(key); !ok {
			return KeyRange{}, false
		}
	}

	if endsAfterAllKeys(rangeEnd) {
		return KeyRange{start: key, end: unboundedEnd()}, true
	}

	if _, ok := DecodeKey(rangeEnd); !ok {
		return KeyRange{}, false
	}

	return KeyRange{start: key, end: rangeEnd}, true
}

// SingleKeyRange is the range holding only ref.
func SingleKeyRange(ref KeyRef) KeyRange {
	return KeyRange{start: EncodeKey(ref)}
}

// KeyRangeBetween is the range [start, end) in etcd key order.
func KeyRangeBetween(start, end KeyRef) KeyRange {
	return KeyRange{start: EncodeKey(start), end: EncodeKey(end)}
}

// KeyRangeFrom is the range of every key >= start.
func KeyRangeFrom(start KeyRef) KeyRange {
	return KeyRange{start: EncodeKey(start), end: unboundedEnd()}
}

// NamespaceKeyRange is the range of every key of namespace, "/{namespace}/"
// up to its etcd prefix end "/{namespace}0".
func NamespaceKeyRange(namespace string) KeyRange {
	return KeyRange{
		start: []byte("/" + namespace + "/"),
		end:   []byte("/" + namespace + namespacePrefixEndPath),
	}
}

// FullKeyRange is the range of every key.
func FullKeyRange() KeyRange {
	return KeyRange{start: []byte{0}, end: unboundedEnd()}
}

// IsSingle reports whether the range holds exactly one key.
func (r KeyRange) IsSingle() bool {
	return len(r.end) == 0
}

// IsUnbounded reports whether the range has no upper bound.
func (r KeyRange) IsUnbounded() bool {
	return bytes.Equal(r.end, []byte{0})
}

// IsFull reports whether the range holds every key.
func (r KeyRange) IsFull() bool {
	return r.IsUnbounded() && startsBeforeAllKeys(r.start)
}

// Namespace returns the one namespace the range is confined to: the namespace
// of a single key, or of a bounded range whose bounds both lie in it, a
// namespace-prefix range ("/{ns}/…" up to "/{ns}0") included. It reports false
// for any other range, which may cover namespaces between its bounds — an
// unbounded range, one starting before every key, or one whose bounds lie in
// different namespaces.
func (r KeyRange) Namespace() (string, bool) {
	start := r.Start()

	if r.IsSingle() {
		return start.Namespace, true
	}

	end, bounded := r.End()
	if !bounded || start.Namespace == "" || start.Namespace != end.Namespace {
		return "", false
	}

	// Both bounds decoding to ns is not enough: a bare start "/{ns}" sorts
	// below "/{ns}-x/…" and "/{ns}.x/…" (both '-' and '.' sort below '/'),
	// so ["/ns", "/ns/z") holds keys of those namespaces too. Only a start
	// inside "/{ns}/" keeps the range within ns, since the end then lies at
	// or below "/{ns}/…" as well.
	if !bytes.HasPrefix(r.start, []byte("/"+start.Namespace+"/")) {
		return "", false
	}

	return start.Namespace, true
}

// Contains reports whether ref lies in the range, in etcd byte order on its
// encoded key. A single-key range compares decoded keys, so "/{ns}" and
// "/{ns}/" both address (ns, "/").
func (r KeyRange) Contains(ref KeyRef) bool {
	if r.IsSingle() {
		return keyDecodesTo(r.start, ref)
	}

	// The lower bound applies to an unbounded range too: `--from-key k` must
	// not hold keys below k.
	encoded := EncodeKey(ref)
	if bytes.Compare(encoded, r.start) < 0 {
		return false
	}

	return r.IsUnbounded() || bytes.Compare(encoded, r.end) < 0
}

// Start returns the decoded lower bound. A range starting before every key
// returns the zero KeyRef, which sorts first in any (namespace, path) order.
func (r KeyRange) Start() KeyRef {
	if !r.IsSingle() && startsBeforeAllKeys(r.start) {
		return KeyRef{}
	}

	ref, _ := DecodeKey(r.start)

	return ref
}

// End returns the decoded upper bound (exclusive), and false for a single key
// or an unbounded range.
//
// A range starting inside "/{ns}/" and ending at "/{ns}0" (the etcd prefix end
// of "/{ns}/") covers exactly the keys of namespace ns, and its end decodes to
// (ns, "0") rather than ("{ns}0", "/"). Both name the same etcd bound, but a
// consumer ordering keys by namespace first would read an end in namespace
// "{ns}0" as also enclosing sibling namespaces such as "{ns}-x", while (ns,
// "0") stops right after the last path of ns.
func (r KeyRange) End() (KeyRef, bool) {
	if r.IsSingle() || r.IsUnbounded() {
		return KeyRef{}, false
	}

	if ns, ok := r.prefixNamespace(); ok {
		return KeyRef{Namespace: ns, Path: namespacePrefixEndPath}, true
	}

	ref, ok := DecodeKey(r.end)

	return ref, ok
}

// prefixNamespace reports whether the range lies entirely within one
// namespace by prefix: the start must lie inside "/{ns}/" (a bare "/{ns}" start
// would also cover keys of sibling namespaces like "/{ns}-x/") and the end must
// be exactly "/{ns}0".
func (r KeyRange) prefixNamespace() (string, bool) {
	if startsBeforeAllKeys(r.start) {
		return "", false
	}

	start, ok := DecodeKey(r.start)
	if !ok {
		return "", false
	}

	ns := start.Namespace
	inside := bytes.HasPrefix(r.start, []byte("/"+ns+"/"))

	return ns, inside && string(r.end) == "/"+ns+namespacePrefixEndPath
}

func unboundedEnd() []byte {
	return []byte{0}
}

// startsBeforeAllKeys reports whether a non-empty bound sorts at or below "/",
// and so precedes every encoded key.
func startsBeforeAllKeys(key []byte) bool {
	return len(key) > 0 && bytes.Compare(key, []byte{'/'}) <= 0
}

// endsAfterAllKeys reports whether a non-empty rangeEnd bounds nothing: either
// etcd's "\x00" (all keys >= start) or a bound whose first byte sorts above
// '/', which every encoded key starts with.
func endsAfterAllKeys(rangeEnd []byte) bool {
	return bytes.Equal(rangeEnd, []byte{0}) || rangeEnd[0] > '/'
}

// keyDecodesTo reports whether DecodeKey(key) would yield ref, without
// allocating: Contains runs once per event for every live watch.
func keyDecodesTo(key []byte, ref KeyRef) bool {
	if len(key) == 0 || key[0] != '/' {
		return false
	}

	rest := key[1:]

	idx := bytes.IndexByte(rest, '/')
	if idx < 0 {
		return len(rest) > 0 && string(rest) == ref.Namespace && ref.Path == "/"
	}

	return idx > 0 && string(rest[:idx]) == ref.Namespace && string(rest[idx:]) == ref.Path
}
