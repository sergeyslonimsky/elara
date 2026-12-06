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
type KeyRange struct {
	kind keyRangeKind
	// key is the single key (keyRangeSingle only).
	key KeyRef
	// start is the encoded lower bound, nil when the range starts before
	// every key.
	start []byte
	// end is the encoded upper bound, exclusive (keyRangeBounded only).
	end []byte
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

	return KeyRange{kind: keyRangeSingle, key: decoded}, nil
}

// NewKeyRange is the multi-key range [start, end) over encoded keys. A nil
// start starts before every key; a nil end leaves the range without an upper
// bound. Any bound given must decode (DecodeKey).
func NewKeyRange(start, end []byte) (KeyRange, error) {
	if start != nil {
		if _, ok := DecodeKey(start); !ok {
			return KeyRange{}, fmt.Errorf("%w: start %q", ErrInvalidKeyRange, start)
		}
	}

	if end == nil {
		return KeyRange{kind: keyRangeUnbounded, start: start}, nil
	}

	if _, ok := DecodeKey(end); !ok {
		return KeyRange{}, fmt.Errorf("%w: end %q", ErrInvalidKeyRange, end)
	}

	return KeyRange{kind: keyRangeBounded, start: start, end: end}, nil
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
	switch r.kind {
	case keyRangeSingle:
		return r.key.Namespace, true
	case keyRangeBounded:
		start, ok := DecodeKey(r.start)
		if !ok {
			return "", false
		}

		ns := start.Namespace
		inside := bytes.HasPrefix(r.start, []byte("/"+ns+"/"))
		endsInside := bytes.Compare(r.end, []byte("/"+ns+"0")) <= 0

		if !inside || !endsInside {
			return "", false
		}

		return ns, true
	case keyRangeInvalid, keyRangeUnbounded:
		return "", false
	default:
		return "", false
	}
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

// Start returns the decoded lower bound: the key of a single-key range, the
// zero KeyRef for a range starting before every key.
func (r KeyRange) Start() KeyRef {
	if r.kind == keyRangeSingle {
		return r.key
	}

	ref, _ := DecodeKey(r.start)

	return ref
}

// End returns the decoded upper bound (exclusive), and false for a single
// key, an unbounded range or an invalid one. The bound is decoded as it is:
// the prefix end "/{ns}0" decodes to ({ns}0, "/").
func (r KeyRange) End() (KeyRef, bool) {
	if r.kind != keyRangeBounded {
		return KeyRef{}, false
	}

	ref, _ := DecodeKey(r.end)

	return ref, true
}
