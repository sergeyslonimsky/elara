package etcdv3

import (
	"bytes"
	"strings"
)

// namespacePrefixEndPath is the path that, joined with a namespace, yields the
// etcd prefix end of "/{namespace}/": '0' is the byte following '/'.
const namespacePrefixEndPath = "0"

// SplitKey decodes an etcd key of the form "/{namespace}/{path}" into (namespace, path).
// The path always starts with a leading "/". Returns ok=false if the key cannot be parsed.
//
// Examples:
//
//	/prod/foo.json             → namespace="prod",    path="/foo.json"
//	/prod/services/api.yaml    → namespace="prod",    path="/services/api.yaml"
//	/prod                      → namespace="prod",    path="/"          (namespace prefix, no config path)
//	foo                        → ok=false (missing leading /)
func SplitKey(etcdKey []byte) (string, string, bool) {
	if len(etcdKey) == 0 || etcdKey[0] != '/' {
		return "", "", false
	}

	rest := etcdKey[1:]

	idx := bytes.IndexByte(rest, '/')
	if idx < 0 {
		// No second slash — whole thing after `/` is namespace with empty path.
		namespace := string(rest)
		if namespace == "" {
			return "", "", false
		}

		return namespace, "/", true
	}

	namespace := string(rest[:idx])
	if namespace == "" {
		return "", "", false
	}

	path := string(rest[idx:]) // keeps leading "/"

	return namespace, path, true
}

// JoinKey encodes (namespace, path) into an etcd key "/{namespace}{path}" where path
// must start with "/". If path is empty it is treated as "/".
func JoinKey(namespace, path string) []byte {
	if path == "" || !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	key := make([]byte, 0, 1+len(namespace)+len(path))
	key = append(key, '/')
	key = append(key, namespace...)
	key = append(key, path...)

	return key
}

// SplitRange decodes a (key, range_end) pair from etcd into storage-level
// (startNS, startPath, endNS, endPath, singleKey).
//
// etcd semantics:
//   - range_end empty → single key at `key`
//   - range_end == []byte{0} → range over all keys >= key
//   - otherwise → range [key, range_end)
//
// This function translates those cases into our namespace/path encoding.
// The caller should treat the returned (endNS, endPath) = ("\x00", "") as
// "scan everything >= start" (matching bbolt.ConfigRepo.RangeQuery semantics).
//
// Bounds outside the encodable keyspace are accepted when they only widen the
// range to its edge, because every encoded key is "/" followed by a non-empty
// namespace. A start that sorts at or below "/" (the "\x00" clientv3 sends for
// WithPrefix or WithFromKey on an empty key, or "/" itself) starts at the first
// key and is returned as namespace "". An end of "\x00", or one whose first
// byte sorts above '/' (such as "0", the prefix end of "/"), runs to the last
// key. So `etcdctl get / --prefix`, `get "" --prefix` and `get --from-key ""`
// all become ("", "", "\x00", ""), a full scan, which checkRangeAccess admits
// only for an unrestricted principal.
//
// A range starting inside "/{ns}/" and ending at "/{ns}0" (the etcd prefix end
// of "/{ns}/") covers exactly the keys of namespace ns, and is returned as
// (ns, "0") rather than ("{ns}0", "/"). JoinKey(ns, "0") yields the same etcd
// bytes, but the split form matters for consumers working on the split parts:
// storage orders keys as namespace + 0x00 + path, so an end bound in namespace
// "{ns}0" would also enclose sibling namespaces such as "{ns}-x", while the end
// bound (ns, "0") stops right after the last path of ns. It also lets access
// checks treat the range as single-namespace.
func SplitRange(key, rangeEnd []byte) (string, string, string, string, bool) {
	if len(rangeEnd) == 0 {
		// single key
		namespace, path, ok := SplitKey(key)
		if !ok {
			return "", "", "", "", false
		}

		return namespace, path, "", "", true
	}

	startNS, startPath, parsed := splitRangeStart(key)
	if !parsed {
		return "", "", "", "", false
	}

	if endsAfterAllKeys(rangeEnd) {
		// scan all keys >= start
		return startNS, startPath, "\x00", "", true
	}

	eNS, ePath, eOk := SplitKey(rangeEnd)
	if !eOk {
		return "", "", "", "", false
	}

	if isNamespacePrefixRange(key, rangeEnd, startNS) {
		return startNS, startPath, startNS, namespacePrefixEndPath, true
	}

	return startNS, startPath, eNS, ePath, true
}

// splitRangeStart decodes the start of a multi-key range. A non-empty start
// that sorts at or below "/" precedes every encoded key and decodes to
// ("", ""), which storage seeks as its first key. An empty start stays
// invalid, as in etcd, which rejects it with "key is not provided".
func splitRangeStart(key []byte) (string, string, bool) {
	if len(key) > 0 && bytes.Compare(key, []byte{'/'}) <= 0 {
		return "", "", true
	}

	return SplitKey(key)
}

// endsAfterAllKeys reports whether a non-empty rangeEnd bounds nothing: either
// etcd's "\x00" (all keys >= start) or a bound whose first byte sorts above
// '/', which every encoded key starts with.
func endsAfterAllKeys(rangeEnd []byte) bool {
	return bytes.Equal(rangeEnd, []byte{0}) || rangeEnd[0] > '/'
}

// isNamespacePrefixRange reports whether [key, rangeEnd) lies entirely within
// namespace ns: key must start with "/{ns}/" (a bare "/{ns}" start would also
// cover keys of sibling namespaces like "/{ns}-x/") and rangeEnd must be
// exactly "/{ns}0".
func isNamespacePrefixRange(key, rangeEnd []byte, ns string) bool {
	nsPrefix := "/" + ns + "/"

	return bytes.HasPrefix(key, []byte(nsPrefix)) && string(rangeEnd) == "/"+ns+namespacePrefixEndPath
}
