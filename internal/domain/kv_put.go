package domain

// KVPairAfterPut returns the key as a Put of value at revision rev leaves it,
// given its state before the Put (nil for a key that did not exist) and the
// lease the Put resolved to (see LeaseAssignment.Resolve).
//
// Storage writes this state into the revision record, and the usecase hands
// the same state to the live watch event. Deriving it twice, once per layer,
// is how a live event once reported lease 0 for a key a replayed event showed
// attached: one copy forgot a field. Both layers call this instead.
func KVPairAfterPut(prev *KVPair, ref KeyRef, value []byte, lease, rev int64) *KVPair {
	kv := &KVPair{
		Namespace:      ref.Namespace,
		Path:           ref.Path,
		Value:          value,
		CreateRevision: rev,
		ModRevision:    rev,
		Version:        1,
		Lease:          lease,
	}

	if prev != nil {
		kv.CreateRevision = prev.CreateRevision
		kv.Version = prev.Version + 1
	}

	return kv
}
