package etcdv3

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
)

// snapshotChunkSize is the payload of one Snapshot message, the size etcd
// sends.
const snapshotChunkSize = 32 * 1024

// errSnapshotSize means the snapshot wrote a different number of bytes than it
// announced, so the RemainingBytes already sent were wrong.
var errSnapshotSize = errors.New("snapshot size mismatch")

// snapshotSender is the io.Writer a snapshot is written into. It cuts the
// bytes into snapshotChunkSize messages, each telling how many bytes remain,
// and finish sends the sha256 of all of them as the last message, which is
// what etcdctl snapshot save expects.
type snapshotSender struct {
	srv     etcdserverpb.Maintenance_SnapshotServer
	version string
	total   int64
	sent    int64
	buf     []byte
	sum     hash.Hash
}

func newSnapshotSender(
	srv etcdserverpb.Maintenance_SnapshotServer,
	total int64,
	version string,
) *snapshotSender {
	return &snapshotSender{srv: srv, version: version, total: total, sum: sha256.New()}
}

// Write buffers p and sends every chunk it fills.
func (s *snapshotSender) Write(p []byte) (int, error) {
	written := 0

	for len(p) > 0 {
		if s.buf == nil {
			// A fresh buffer per message: Send may still hold the previous one.
			s.buf = make([]byte, 0, snapshotChunkSize)
		}

		n := copy(s.buf[len(s.buf):cap(s.buf)], p)
		s.buf = s.buf[:len(s.buf)+n]
		p = p[n:]
		written += n

		if len(s.buf) == cap(s.buf) {
			if err := s.flush(); err != nil {
				return written, err
			}
		}
	}

	return written, nil
}

// finish sends the partly filled last chunk and then the checksum.
func (s *snapshotSender) finish() error {
	if err := s.flush(); err != nil {
		return err
	}

	if s.sent != s.total {
		return fmt.Errorf("%w: announced %d bytes, wrote %d", errSnapshotSize, s.total, s.sent)
	}

	return s.send(&etcdserverpb.SnapshotResponse{Blob: s.sum.Sum(nil), Version: s.version})
}

func (s *snapshotSender) flush() error {
	if len(s.buf) == 0 {
		return nil
	}

	chunk := s.buf
	s.buf = nil
	s.sent += int64(len(chunk))
	s.sum.Write(chunk)

	return s.send(&etcdserverpb.SnapshotResponse{
		RemainingBytes: uint64(max(s.total-s.sent, 0)),
		Blob:           chunk,
		Version:        s.version,
	})
}

func (s *snapshotSender) send(resp *etcdserverpb.SnapshotResponse) error {
	if err := s.srv.Send(resp); err != nil {
		return fmt.Errorf("send snapshot chunk: %w", err)
	}

	return nil
}
