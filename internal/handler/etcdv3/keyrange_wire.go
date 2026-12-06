package etcdv3

import (
	"bytes"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// parseKeyRange decodes an etcd (key, range_end) pair from the wire:
//   - an empty rangeEnd selects the single key at key;
//   - a rangeEnd of "\x00" selects every key >= key;
//   - otherwise the range is [key, rangeEnd).
//
// Bounds outside the encodable keyspace are accepted when they only widen the
// range to its edge, because every encoded key is "/" followed by a non-empty
// namespace. A non-empty start that sorts at or below "/" (the "\x00" clientv3
// sends for WithPrefix or WithFromKey on an empty key, or "/" itself) starts
// at the first key. An end whose first byte sorts above '/' (such as "0", the
// prefix end of "/") runs to the last key, like "\x00". So `etcdctl get /
// --prefix`, `get "" --prefix` and `get --from-key ""` all yield the full
// keyspace.
//
// An empty start with a non-empty rangeEnd stays invalid, as in etcd, which
// rejects it with "key is not provided". A single key and any other bound must
// decode; the domain constructors check that.
func parseKeyRange(key, rangeEnd []byte) (domain.KeyRange, bool) {
	if len(rangeEnd) == 0 {
		ref, ok := domain.DecodeKey(key)
		if !ok {
			return domain.KeyRange{}, false
		}

		kr, err := domain.SingleKeyRange(ref)

		return kr, err == nil
	}

	if len(key) == 0 {
		return domain.KeyRange{}, false
	}

	start := key
	if bytes.Compare(key, []byte{'/'}) <= 0 {
		start = nil
	}

	var end []byte
	if !endsAfterAllKeys(rangeEnd) {
		end = rangeEnd
	}

	kr, err := domain.NewKeyRange(start, end)

	return kr, err == nil
}

// Names of the bounds of an etcd range, as the protocol calls them.
const (
	boundKey      = "key"
	boundRangeEnd = "range_end"
)

// rejectedBound names the bound of a (key, rangeEnd) pair that parseKeyRange
// rejected, and returns it: the key when the key alone is unusable, otherwise
// range_end, so the error a client sees points at the bound it got wrong.
func rejectedBound(key, rangeEnd []byte) (string, []byte) {
	if len(rangeEnd) == 0 || len(key) == 0 {
		return boundKey, key
	}

	if bytes.Compare(key, []byte{'/'}) > 0 {
		if _, ok := domain.DecodeKey(key); !ok {
			return boundKey, key
		}
	}

	return boundRangeEnd, rangeEnd
}

// invalidRange reports a (key, rangeEnd) pair parseKeyRange rejected. A bad
// key keeps invalidKey's errors; a bad range_end is named as such.
func invalidRange(key, rangeEnd []byte) error {
	bound, value := rejectedBound(key, rangeEnd)
	if bound == boundKey {
		return invalidKey(key)
	}

	return status.Errorf(codes.InvalidArgument, "invalid %s encoding: %q", bound, string(value))
}

// endsAfterAllKeys reports whether a non-empty rangeEnd bounds nothing: either
// etcd's "\x00" (all keys >= start) or a bound whose first byte sorts above
// '/', which every encoded key starts with.
func endsAfterAllKeys(rangeEnd []byte) bool {
	return bytes.Equal(rangeEnd, []byte{0}) || rangeEnd[0] > '/'
}
