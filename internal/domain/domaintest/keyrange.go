// Package domaintest builds domain values for tests. Its constructors panic on
// input the domain rejects, which in a test is a bug in the test.
package domaintest

import "github.com/sergeyslonimsky/elara/internal/domain"

// SingleKeyRange is the range holding only ref.
func SingleKeyRange(ref domain.KeyRef) domain.KeyRange {
	kr, err := domain.SingleKeyRange(ref)
	if err != nil {
		panic(err)
	}

	return kr
}

// KeyRangeBetween is the range [start, end) in etcd key order.
func KeyRangeBetween(start, end domain.KeyRef) domain.KeyRange {
	return mustRange(domain.EncodeKey(start), domain.EncodeKey(end))
}

// KeyRangeFrom is the range of every key >= start.
func KeyRangeFrom(start domain.KeyRef) domain.KeyRange {
	return mustRange(domain.EncodeKey(start), nil)
}

// NamespaceKeyRange is the range of every key of namespace: "/{namespace}/"
// up to its etcd prefix end "/{namespace}0".
func NamespaceKeyRange(namespace string) domain.KeyRange {
	return mustRange([]byte("/"+namespace+"/"), []byte("/"+namespace+"0"))
}

// FullKeyRange is the range of every key.
func FullKeyRange() domain.KeyRange {
	return mustRange(nil, nil)
}

// KeyRange is the range [start, end) over raw etcd keys; nil bounds as in
// domain.NewKeyRange.
func KeyRange(start, end []byte) domain.KeyRange {
	return mustRange(start, end)
}

func mustRange(start, end []byte) domain.KeyRange {
	kr, err := domain.NewKeyRange(start, end)
	if err != nil {
		panic(err)
	}

	return kr
}
