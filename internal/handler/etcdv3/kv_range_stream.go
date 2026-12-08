package etcdv3

import (
	"fmt"
	"math"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

const (
	// rangeStreamInitialChunk is the key count of a stream's first chunk, as
	// in etcd. Later chunks grow or shrink toward rangeStreamTargetBytes.
	rangeStreamInitialChunk int64 = 10
	// rangeStreamTargetBytes is the size a chunk aims for: etcd's default
	// --max-request-bytes, which is what sizes its chunks.
	rangeStreamTargetBytes = 3 * 512 * 1024
)

// RangeStream answers a RangeRequest as a stream of chunks whose merge
// (proto.Merge in order) is the RangeResponse Range would give, as etcd 3.7
// does:
//   - every chunk carries a disjoint, key-ordered slice of the kvs;
//   - header, more and count travel on the last chunk only;
//   - a count_only request is answered by that last chunk alone.
//
// The stream is one point-in-time read without holding one transaction open
// for its length: the first chunk reads the current revision, unless the
// request names one, and every later chunk reads at that revision from the
// revision records. A retention prune overtaking a slow stream fails it with
// ErrGRPCCompacted, as compaction does in etcd.
//
// Authorization is the Range check on the whole request, made once: every
// chunk reads a sub-range of the range authorized.
func (s *KVServer) RangeStream(
	req *etcdserverpb.RangeRequest,
	stream etcdserverpb.KV_RangeStreamServer,
) error {
	if err := checkRangeStreamRequest(req); err != nil {
		return err
	}

	kr, ok := parseKeyRange(req.GetKey(), req.GetRangeEnd())
	if !ok {
		return invalidRange(req.GetKey(), req.GetRangeEnd())
	}

	ctx := stream.Context()

	if err := authorizeRange(ctx, s.authz, kr, domain.ActionRead); err != nil {
		return err
	}

	rs := rangeStreamer{server: s, req: req, stream: stream}

	if req.GetCountOnly() {
		return rs.sendCountOnly(kr)
	}

	return rs.run(kr)
}

// checkRangeStreamRequest refuses what etcd's RangeStream refuses before
// reading: a stream is cut in key order, so it cannot honour another sort
// order, nor revision filters that would drop keys from a chunk after its
// limit was applied.
func checkRangeStreamRequest(req *etcdserverpb.RangeRequest) error {
	if len(req.GetKey()) == 0 {
		return invalidKey(req.GetKey())
	}

	if !isKeyOrder(req.GetSortOrder(), req.GetSortTarget()) {
		return status.Errorf(codes.Unimplemented, "RangeStream does not support custom sort orders")
	}

	if hasRevisionBounds(req) {
		return status.Errorf(codes.Unimplemented, "RangeStream does not support revision filters")
	}

	return nil
}

// isKeyOrder reports whether a sort leaves keys in ascending key order, the
// order the store walks them in.
func isKeyOrder(order etcdserverpb.RangeRequest_SortOrder, target etcdserverpb.RangeRequest_SortTarget) bool {
	return order == etcdserverpb.RangeRequest_NONE ||
		(order == etcdserverpb.RangeRequest_ASCEND && target == etcdserverpb.RangeRequest_KEY)
}

// rangeStreamer is the state of one RangeStream call.
type rangeStreamer struct {
	server *KVServer
	req    *etcdserverpb.RangeRequest
	stream etcdserverpb.KV_RangeStreamServer
}

func (rs rangeStreamer) sendCountOnly(kr domain.KeyRange) error {
	kvs, current, _, err := rs.read(kr, 0, rs.req.GetRevision(), true)
	if err != nil {
		return err
	}

	return rs.send(&etcdserverpb.RangeResponse{Header: newHeader(current), Count: int64(len(kvs))})
}

func (rs rangeStreamer) run(kr domain.KeyRange) error {
	totalLimit := rs.req.GetLimit()
	if totalLimit <= 0 {
		totalLimit = math.MaxInt64
	}

	pos := &streamPos{
		kr:         kr,
		chunkLimit: min(rangeStreamInitialChunk, totalLimit),
		totalLimit: totalLimit,
		revision:   rs.req.GetRevision(),
	}

	for {
		done, err := rs.step(pos)
		if err != nil || done {
			return err
		}
	}
}

// streamPos is where a stream stands between two chunks.
type streamPos struct {
	// kr is the range still to read.
	kr domain.KeyRange
	// chunkLimit is the key count of the next chunk; totalLimit that of the
	// whole stream.
	chunkLimit, totalLimit int64
	// revision is the revision every chunk after the first reads at;
	// headerRev the store's revision when the stream began.
	revision, headerRev int64
	// sent counts the keys sent so far.
	sent int64
}

// step reads and sends one chunk, and reports whether it was the last.
func (rs rangeStreamer) step(pos *streamPos) (bool, error) {
	kvs, current, more, err := rs.read(pos.kr, pos.chunkLimit, pos.revision, rs.req.GetKeysOnly())
	if err != nil {
		return false, err
	}

	// The header revision is the store's revision when the stream began; a
	// stream without a revision of its own reads every later chunk at it.
	if pos.headerRev == 0 {
		pos.headerRev = current
		if pos.revision == 0 {
			pos.revision = current
		}
	}

	out := &etcdserverpb.RangeResponse{Kvs: kvsToProto(kvs)}
	pos.sent += int64(len(kvs))

	done := !more || pos.sent >= pos.totalLimit
	if done {
		if err := rs.finish(out, kvs, more, pos.headerRev, pos.revision, pos.sent); err != nil {
			return false, err
		}
	}

	if err := rs.send(out); err != nil {
		return false, err
	}

	if done {
		return true, nil
	}

	if pos.kr, err = rs.after(kvs); err != nil {
		return false, err
	}

	pos.chunkLimit = min(nextChunkLimit(pos.chunkLimit, proto.Size(out)), pos.totalLimit-pos.sent)

	return false, nil
}

// finish fills the fields only the last chunk carries. When the limit cut the
// stream short, count still counts every key in the range, as Range's does, so
// the keys after the last one sent are counted at the stream's revision.
func (rs rangeStreamer) finish(
	out *etcdserverpb.RangeResponse,
	kvs []*domain.KVPair,
	more bool,
	headerRev, revision, sent int64,
) error {
	out.Header = newHeader(headerRev)
	out.More = more
	out.Count = sent

	if !more {
		return nil
	}

	rest, err := rs.after(kvs)
	if err != nil {
		return err
	}

	remaining, _, _, err := rs.read(rest, 0, revision, true)
	if err != nil {
		return err
	}

	out.Count += int64(len(remaining))

	return nil
}

// after is the request's range from just past the last key of kvs on: the
// lowest key above it is that key followed by a NUL byte.
func (rs rangeStreamer) after(kvs []*domain.KVPair) (domain.KeyRange, error) {
	last := kvs[len(kvs)-1]
	next := append(domain.EncodeKey(domain.KeyRef{Namespace: last.Namespace, Path: last.Path}), 0)

	kr, ok := parseKeyRange(next, rs.req.GetRangeEnd())
	if !ok {
		return domain.KeyRange{}, status.Errorf(codes.Internal, "range stream: no range after %q", next)
	}

	return kr, nil
}

func (rs rangeStreamer) read(
	kr domain.KeyRange,
	limit, revision int64,
	keysOnly bool,
) ([]*domain.KVPair, int64, bool, error) {
	kvs, current, more, err := rs.server.usecase.RangeQuery(
		rs.stream.Context(),
		kr,
		configuc.KVRangeOpts{Limit: limit, Revision: revision, KeysOnly: keysOnly},
	)
	if err != nil {
		if revErr := revisionError(err); revErr != nil {
			return nil, 0, false, revErr
		}

		return nil, 0, false, status.Errorf(codes.Internal, "range stream: %v", err)
	}

	return kvs, current, more, nil
}

func (rs rangeStreamer) send(resp *etcdserverpb.RangeResponse) error {
	if err := rs.stream.Send(&etcdserverpb.RangeStreamResponse{RangeResponse: resp}); err != nil {
		return fmt.Errorf("send range stream chunk: %w", err)
	}

	return nil
}

// nextChunkLimit sizes the next chunk from the last one, as etcd does: it
// doubles the key count of a chunk under half the target size and halves that
// of one over twice the target, so chunks near the target do not oscillate.
// It never returns 0, which would mean no limit.
func nextChunkLimit(last int64, lastSize int) int64 {
	switch {
	case lastSize < rangeStreamTargetBytes/2:
		last *= 2
	case lastSize > rangeStreamTargetBytes*2:
		last /= 2
	}

	return max(last, 1)
}

func kvsToProto(kvs []*domain.KVPair) []*mvccpb.KeyValue {
	out := make([]*mvccpb.KeyValue, 0, len(kvs))
	for _, kv := range kvs {
		out = append(out, kvPairToProto(kv))
	}

	return out
}
