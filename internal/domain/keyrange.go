package domain

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidKeyRange reports a key range whose bounds do not address Elara
// keys.
var ErrInvalidKeyRange = errors.New("invalid key range")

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
// with "/", whose namespace is empty, or whose namespace holds a NUL byte.
//
// NUL is refused because storage joins namespace and path with it: the key
// "/a\x00b/c" would be stored as "a" + NUL + "b" + NUL + "/c" and read back
// as a key of namespace "a", escaping the checks made for "a\x00b". Nothing
// else about the namespace is checked here, so reading a namespace that does
// not exist keeps working.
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

	namespace, path := rest, []byte("/")
	if idx := bytes.IndexByte(rest, '/'); idx >= 0 {
		namespace, path = rest[:idx], rest[idx:]
	}

	if len(namespace) == 0 || bytes.IndexByte(namespace, 0) >= 0 {
		return KeyRef{}, false
	}

	return KeyRef{Namespace: string(namespace), Path: string(path)}, true
}

// DecodeStorableKey decodes key like DecodeKey and also reports false when its
// path holds a NUL byte, which no stored key may: storage files a key's
// revision records under "<ns>\x00<path>\x00", so the records of "/a\x00b"
// would sort among those of "/a" and be skipped by a walk over "/a".
//
// Only keys being written are checked this way. A range bound may hold NUL,
// since clients page with start = lastKey + "\x00", which names no stored key.
func DecodeStorableKey(key []byte) (KeyRef, bool) {
	ref, ok := DecodeKey(key)
	if !ok || strings.IndexByte(ref.Path, 0) >= 0 {
		return KeyRef{}, false
	}

	return ref, true
}

type keyRangeKind uint8

const (
	keyRangeInvalid keyRangeKind = iota
	keyRangeSingle
	keyRangeBounded
	keyRangeUnbounded
)

// KeyRange is a range of Elara keys in etcd key order: a single key, the
// half-open interval [start, end), or every key from start on. A multi-key
// range keeps its bounds as etcd bytes, because membership is defined by etcd
// byte order on encoded keys.
//
// The zero value is invalid: it holds no key and is confined to no namespace,
// and storage refuses it. Build a range with SingleKeyRange or NewKeyRange.
// A range is immutable: the constructors copy the bounds they are given, and
// everything derived from them is computed once, there.
type KeyRange struct {
	kind keyRangeKind
	// key is the single key (keyRangeSingle only).
	key KeyRef
	// start is the encoded lower bound, nil when the range starts before
	// every key.
	start []byte
	// end is the encoded upper bound, exclusive (keyRangeBounded only).
	end []byte
	// startRef and endRef are start and end decoded.
	startRef, endRef KeyRef
	// namespace is the namespace the range is confined to, when confined.
	namespace string
	confined  bool
}

// SingleKeyRange is the range holding only ref. The namespace must be
// non-empty and free of "/" and NUL, so that the key encodes and decodes back
// to ref (see DecodeKey).
func SingleKeyRange(ref KeyRef) (KeyRange, error) {
	if strings.ContainsRune(ref.Namespace, '/') {
		return KeyRange{}, fmt.Errorf("%w: namespace %q", ErrInvalidKeyRange, ref.Namespace)
	}

	decoded, ok := DecodeKey(EncodeKey(ref))
	if !ok {
		return KeyRange{}, fmt.Errorf("%w: namespace %q", ErrInvalidKeyRange, ref.Namespace)
	}

	return KeyRange{
		kind:      keyRangeSingle,
		key:       decoded,
		startRef:  decoded,
		namespace: decoded.Namespace,
		confined:  true,
	}, nil
}

// NewKeyRange is the multi-key range [start, end) over encoded keys. A nil
// start starts before every key; a nil end leaves the range without an upper
// bound. Any bound given must decode (DecodeKey). The bounds are copied.
func NewKeyRange(start, end []byte) (KeyRange, error) {
	r := KeyRange{kind: keyRangeUnbounded}

	if start != nil {
		ref, ok := DecodeKey(start)
		if !ok {
			return KeyRange{}, fmt.Errorf("%w: start %q", ErrInvalidKeyRange, start)
		}

		r.start, r.startRef = bytes.Clone(start), ref
	}

	if end != nil {
		ref, ok := DecodeKey(end)
		if !ok {
			return KeyRange{}, fmt.Errorf("%w: end %q", ErrInvalidKeyRange, end)
		}

		r.kind, r.end, r.endRef = keyRangeBounded, bytes.Clone(end), ref
		r.namespace, r.confined = confinedNamespace(r.start, r.startRef.Namespace, r.end)
	}

	return r, nil
}

// IsValid reports whether the range was built by a constructor.
func (r KeyRange) IsValid() bool {
	return r.kind != keyRangeInvalid
}

// IsSingle reports whether the range holds exactly one key.
func (r KeyRange) IsSingle() bool {
	return r.kind == keyRangeSingle
}

// IsUnbounded reports whether the range has no upper bound.
func (r KeyRange) IsUnbounded() bool {
	return r.kind == keyRangeUnbounded
}

// IsFull reports whether the range holds every key.
func (r KeyRange) IsFull() bool {
	return r.kind == keyRangeUnbounded && r.start == nil
}

// Namespace returns the one namespace the range is confined to: the namespace
// of a single key, or the namespace ns of a bounded range that starts inside
// "/{ns}/" and ends no later than "/{ns}0", the etcd prefix end of "/{ns}/".
// Every key such a range holds belongs to ns.
//
// It reports false for any other range, which may hold keys of several
// namespaces: an unbounded range, one starting before every key, one
// starting at a bare "/{ns}" (below "/{ns}-x/…" and "/{ns}.x/…", as '-' and
// '.' sort below '/'), or one ending past "/{ns}0". It also reports false for
// an invalid range.
func (r KeyRange) Namespace() (string, bool) {
	return r.namespace, r.confined
}

// Contains reports whether ref lies in the range, in etcd byte order on its
// encoded key. A single-key range compares decoded keys, so "/{ns}" and
// "/{ns}/" both address (ns, "/"). An invalid range holds nothing.
func (r KeyRange) Contains(ref KeyRef) bool {
	switch r.kind {
	case keyRangeSingle:
		return ref == r.key
	case keyRangeBounded, keyRangeUnbounded:
		// The lower bound applies to an unbounded range too: `--from-key k`
		// must not hold keys below k.
		encoded := EncodeKey(ref)
		if r.start != nil && bytes.Compare(encoded, r.start) < 0 {
			return false
		}

		return r.kind == keyRangeUnbounded || bytes.Compare(encoded, r.end) < 0
	case keyRangeInvalid:
		return false
	default:
		return false
	}
}

// Start and End are the decoded bounds, as hints for positioning a scan in
// storage. Decoding loses information: a bare "/{ns}" and "/{ns}/" both decode
// to (ns, "/"), though "/{ns}-x/…" lies between them. Never decide membership
// or confinement from them; that is what Contains and Namespace are for.

// Start returns the decoded lower bound: the key of a single-key range, the
// zero KeyRef for a range starting before every key.
func (r KeyRange) Start() KeyRef {
	return r.startRef
}

// End returns the decoded upper bound (exclusive), and false for a single
// key, an unbounded range or an invalid one. The bound is decoded as it is:
// the prefix end "/{ns}0" decodes to ({ns}0, "/").
func (r KeyRange) End() (KeyRef, bool) {
	return r.endRef, r.kind == keyRangeBounded
}

// confinedNamespace reports the namespace ns a bounded range [start, end) is
// confined to: start lies inside "/{ns}/" (startNS is its decoded namespace)
// and end is no later than "/{ns}0", so every key between them is a key of ns.
func confinedNamespace(start []byte, startNS string, end []byte) (string, bool) {
	if start == nil {
		return "", false
	}

	prefix, prefixEnd := NamespacePrefix(startNS)
	inside := bytes.HasPrefix(start, prefix)
	endsInside := bytes.Compare(end, prefixEnd) <= 0

	if !inside || !endsInside {
		return "", false
	}

	return startNS, true
}

// NamespacePrefix is the etcd key range holding exactly the keys of namespace
// ns: the prefix "/{ns}/" (first result) and its range end "/{ns}0" (second),
// as etcdctl --prefix computes it. A range within it is confined to ns
// (KeyRange.Namespace).
func NamespacePrefix(ns string) ([]byte, []byte) {
	return []byte("/" + ns + "/"), []byte("/" + ns + "0")
}
