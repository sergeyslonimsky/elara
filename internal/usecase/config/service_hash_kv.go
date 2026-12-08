package config

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash"
	"hash/crc32"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// HashKV hashes the key space as it is at revision; 0 means the current
// revision. Two stores with the same keys, values and revisions hash the same.
//
// Only the current revision is hashed. The revision records could rebuild the
// key space at any revision from the compacted one on, deleted keys included,
// but hashing it is not implemented. An older revision fails with
// domain.ErrRevisionUnavailable, a later one with domain.ErrFutureRevision.
//
// The revision and the keys are read from one snapshot, so a concurrent write
// can never land between them. The keys are streamed into the hash, never
// collected, so hashing a large store does not hold it in memory.
func (s *Service) HashKV(ctx context.Context, revision int64) (KVHash, error) {
	out, err := storage.InReadTx(ctx, s.txm, func(ctx context.Context) (KVHash, error) {
		current, err := s.kv.CurrentRevisionValue(ctx)
		if err != nil {
			return KVHash{}, fmt.Errorf("current revision: %w", err)
		}

		switch {
		case revision > current:
			return KVHash{}, fmt.Errorf("revision %d, current %d: %w", revision, current, domain.ErrFutureRevision)
		case revision > 0 && revision < current:
			return KVHash{}, fmt.Errorf(
				"revision %d, current %d: %w", revision, current, domain.ErrRevisionUnavailable,
			)
		}

		h := crc32.New(crc32.MakeTable(crc32.Castagnoli))

		err = s.kv.WalkKVs(ctx, func(kv *domain.KVPair) error {
			writeKV(h, kv)

			return nil
		})
		if err != nil {
			return KVHash{}, fmt.Errorf("walk: %w", err)
		}

		return KVHash{Hash: h.Sum32(), Revision: current}, nil
	})
	if err != nil {
		return KVHash{}, fmt.Errorf("hash kv: %w", err)
	}

	return out, nil
}

// writeKV feeds one pair into the CRC; pairs are fed in etcd key order.
// Variable-length fields are length-prefixed, so no two different key spaces
// produce the same input.
func writeKV(h hash.Hash32, kv *domain.KVPair) {
	writeBytes(h, domain.EncodeKey(domain.KeyRef{Namespace: kv.Namespace, Path: kv.Path}))
	writeBytes(h, kv.Value)
	writeInt(h, kv.CreateRevision)
	writeInt(h, kv.ModRevision)
	writeInt(h, kv.Version)
	writeInt(h, kv.Lease)
}

func writeBytes(h hash.Hash32, b []byte) {
	writeInt(h, int64(len(b)))
	_, _ = h.Write(b) // hash.Hash never returns an error
}

func writeInt(h hash.Hash32, v int64) {
	var buf [8]byte

	binary.BigEndian.PutUint64(buf[:], uint64(v))
	_, _ = h.Write(buf[:])
}
