package config

import (
	"bytes"
	"slices"
	"strings"

	"github.com/sergeyslonimsky/elara/internal/domain"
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

// rangeVisitor is called for each key walkRange visits, with the raw storage
// key and meta value. Returning stop ends the walk.
type rangeVisitor func(key, value []byte, ref domain.KeyRef) (stop bool, err error)

// walkRange visits the keys of kr in etcd key order. kr must be valid.
func walkRange(c bbolt.Cursor, kr domain.KeyRange, visit rangeVisitor) error {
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
		_, err := walkNamespace(c, kr, ns, kr.Start().Path, visit)

		return err
	}

	for _, ns := range namespacesInEtcdOrder(c) {
		if !namespaceMayIntersect(kr, ns) {
			continue
		}

		stop, err := walkNamespace(c, kr, ns, "", visit)
		if err != nil || stop {
			return err
		}
	}

	return nil
}

// walkNamespace visits the keys of namespace ns that kr contains, from path
// fromPath on. Within a namespace the contained keys are one contiguous run,
// so the walk ends at the first key past it.
func walkNamespace(
	c bbolt.Cursor,
	kr domain.KeyRange,
	ns, fromPath string,
	visit rangeVisitor,
) (bool, error) {
	prefix := configKey(ns, "")
	inRun := false

	for k, v := c.Seek(configKey(ns, fromPath)); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
		_, path := parseConfigKey(k)
		ref := domain.KeyRef{Namespace: ns, Path: path}

		if !kr.Contains(ref) {
			if inRun {
				return false, nil
			}

			continue
		}

		inRun = true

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
func namespacesInEtcdOrder(c bbolt.Cursor) []string {
	var namespaces []string

	for k, _ := c.First(); k != nil; k, _ = c.Seek([]byte(namespaces[len(namespaces)-1] + "\x01")) {
		ns, _ := parseConfigKey(k)
		namespaces = append(namespaces, ns)
	}

	slices.SortFunc(namespaces, func(a, b string) int {
		return strings.Compare(a+"/", b+"/")
	})

	return namespaces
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
