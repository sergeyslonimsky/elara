package etcdv3

//go:generate mockgen -destination=mocks/kv_server_mock.go -package=etcdv3_mock -source=kv_server.go

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sort"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

// KVUsecase is the usecase surface the KV server translates etcd wire
// requests onto. Backed by usecase/config.Service (see service_kv.go) —
// KVServer no longer talks to ConfigRepo directly.
type KVUsecase interface {
	CurrentRevisionValue(ctx context.Context) (int64, error)
	RangeQuery(
		ctx context.Context,
		kr domain.KeyRange,
		opts configuc.KVRangeOpts,
	) (configuc.KVRangeResult, error)
	// RangeKVs is RangeQuery without the current-revision fetch — for
	// compare-only callers (evalCompare) that discard it anyway.
	RangeKVs(
		ctx context.Context,
		kr domain.KeyRange,
		opts configuc.KVRangeOpts,
	) ([]*domain.KVPair, bool, error)
	PutKey(
		ctx context.Context,
		op configuc.KVPutOp,
	) (*domain.KVPair, int64, error)
	DeleteRangeKeys(
		ctx context.Context,
		kr domain.KeyRange,
		returnPrev bool,
	) ([]*domain.KVPair, int64, error)
	// Txn evaluates the guard and runs one branch atomically, publishing watch
	// events only after the commit.
	Txn(ctx context.Context, in configuc.KVTxnInput) (configuc.KVTxnResult, error)
	// Compact validates a compaction request against the revision bounds and
	// returns the current revision. It never deletes history.
	Compact(ctx context.Context, revision int64) (int64, error)
}

// KVServer implements etcdserverpb.KVServer backed by usecase/config.
//
// It does not publish watch events. Notification is ordered against the
// transaction that produced it, so it belongs to the layer that owns the
// transaction boundary — see docs/adr/0003-responsibility-placement.md.
type KVServer struct {
	etcdserverpb.UnimplementedKVServer

	usecase KVUsecase
	authz   Authorizer
	metrics *kvMetrics
}

func NewKVServer(usecase KVUsecase, authz Authorizer) *KVServer {
	return &KVServer{usecase: usecase, authz: authz, metrics: newKVMetrics()}
}

func (s *KVServer) Range(
	ctx context.Context,
	req *etcdserverpb.RangeRequest,
) (*etcdserverpb.RangeResponse, error) {
	kr, ok := parseKeyRange(req.GetKey(), req.GetRangeEnd())
	if !ok {
		return nil, invalidRange(req.GetKey(), req.GetRangeEnd())
	}

	if err := authorizeRange(ctx, s.authz, kr, domain.ActionRead); err != nil {
		return nil, err
	}

	res, err := s.usecase.RangeQuery(ctx, kr, rangeOpts(req))
	if err != nil {
		if revErr := revisionError(err); revErr != nil {
			return nil, revErr
		}

		return nil, status.Errorf(codes.Internal, "range query: %v", err)
	}

	return buildRangeResponse(req, res), nil
}

// buildRangeResponse shapes matched pairs into a Range response. Shared with the
// Txn path so a range nested in a transaction comes back byte-identical to the
// same range issued on its own — sort order, count-only and the header all being
// properties of the request rather than of the stored data.
//
// count is etcd's: every key in the range, before the limit and before the
// revision filters, as the store counted it. more is relative to what the
// filters leave: it reports keys past the limit among those.
func buildRangeResponse(
	req *etcdserverpb.RangeRequest,
	res configuc.KVRangeResult,
) *etcdserverpb.RangeResponse {
	protoKVs := filterByRevisionBounds(req, kvsToProto(res.KVs))

	sortKVs(protoKVs, req.GetSortOrder(), req.GetSortTarget())

	// The store cut the range itself only when the limit was pushed down to it
	// (see rangeOpts), which happens without a sort or filters to apply here.
	more := res.More

	// Applying the limit here, after the sort, is what makes a sorted range mean
	// what etcd means by it. The store walks keys in key order, so it can only
	// honour a limit by key; taking the first N there and sorting afterwards
	// answers with the first N *keys* re-ordered, not the first N by the
	// requested target. That difference is invisible until a client asks for
	// "the single oldest key by create revision" — which is exactly what
	// clientv3's WithFirstCreate does, and what every lock and election recipe
	// is built on (see rangeOpts).
	if limit := req.GetLimit(); limit > 0 && int64(len(protoKVs)) > limit {
		protoKVs = protoKVs[:limit]
		more = true
	}

	// etcd answers count_only without reading a key, so it never reports more.
	if req.GetCountOnly() {
		protoKVs = nil
		more = false
	}

	// A keys-only range sorted by value had its values read for the sort (see
	// rangeOpts); they are dropped only now, after it.
	if req.GetKeysOnly() {
		for _, kv := range protoKVs {
			kv.Value = nil
		}
	}

	return &etcdserverpb.RangeResponse{
		Header: newHeader(res.Revision),
		Kvs:    protoKVs,
		More:   more,
		Count:  res.Count,
	}
}

func (s *KVServer) Put(
	ctx context.Context,
	req *etcdserverpb.PutRequest,
) (*etcdserverpb.PutResponse, error) {
	ref, ok := domain.DecodeStorableKey(req.GetKey())
	if !ok {
		return nil, invalidKey(req.GetKey())
	}

	if err := s.checkAccess(ctx, ref, domain.ActionWrite); err != nil {
		return nil, err
	}

	op, err := putOp(ref, req)
	if err != nil {
		return nil, err
	}

	prev, newRev, err := s.usecase.PutKey(ctx, op)
	if err != nil {
		s.recordRejectedWrite(ctx, "put", ref.Namespace, err)

		return nil, toKVStatus(ctx, err, "put", ref.Path)
	}

	resp := &etcdserverpb.PutResponse{
		Header: newHeader(newRev),
	}

	if req.GetPrevKv() && prev != nil {
		resp.PrevKv = kvPairToProto(prev)
	}

	return resp, nil
}

func (s *KVServer) DeleteRange(
	ctx context.Context,
	req *etcdserverpb.DeleteRangeRequest,
) (*etcdserverpb.DeleteRangeResponse, error) {
	kr, ok := parseKeyRange(req.GetKey(), req.GetRangeEnd())
	if !ok {
		return nil, invalidRange(req.GetKey(), req.GetRangeEnd())
	}

	if err := authorizeRange(ctx, s.authz, kr, domain.ActionWrite); err != nil {
		return nil, err
	}

	deleted, newRev, err := s.usecase.DeleteRangeKeys(ctx, kr, req.GetPrevKv())
	if err != nil {
		start := kr.Start()
		s.recordRejectedWrite(ctx, "delete", start.Namespace, err)

		return nil, toKVStatus(ctx, err, "delete range", start.Path)
	}

	if newRev == 0 {
		// Nothing was deleted — return current revision.
		newRev, err = s.usecase.CurrentRevisionValue(ctx)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "get revision: %v", err)
		}
	}

	return buildDeleteRangeResponse(newRev, deleted, req.GetPrevKv()), nil
}

// Compact answers etcd's errors for a revision above the current one or at or
// below the compacted one, and succeeds otherwise without deleting anything:
// history is bounded by the server's retention window only (see
// usecase/config.Service.Compact). Physical changes nothing — there is no
// deletion to wait for — so it gets the same answer.
func (s *KVServer) Compact(
	ctx context.Context,
	req *etcdserverpb.CompactionRequest,
) (*etcdserverpb.CompactionResponse, error) {
	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpCompact); err != nil {
		return nil, err
	}

	rev, err := s.usecase.Compact(ctx, req.GetRevision())
	if err != nil {
		if rerr := revisionError(err); rerr != nil {
			return nil, rerr
		}

		return nil, status.Errorf(codes.Internal, "compact: %v", err)
	}

	return &etcdserverpb.CompactionResponse{Header: newHeader(rev)}, nil
}

func buildDeleteRangeResponse(
	newRev int64,
	deleted []*domain.KVPair,
	prevKv bool,
) *etcdserverpb.DeleteRangeResponse {
	resp := &etcdserverpb.DeleteRangeResponse{
		Header:  newHeader(newRev),
		Deleted: int64(len(deleted)),
	}

	if prevKv {
		resp.PrevKvs = make([]*mvccpb.KeyValue, 0, len(deleted))
		for _, kv := range deleted {
			resp.PrevKvs = append(resp.PrevKvs, kvPairToProto(kv))
		}
	}

	return resp
}

func kvPairToProto(kv *domain.KVPair) *mvccpb.KeyValue {
	return &mvccpb.KeyValue{
		Key:            domain.EncodeKey(domain.KeyRef{Namespace: kv.Namespace, Path: kv.Path}),
		Value:          kv.Value,
		CreateRevision: kv.CreateRevision,
		ModRevision:    kv.ModRevision,
		Version:        kv.Version,
		Lease:          kv.Lease,
	}
}

// filterByRevisionBounds applies the four revision predicates a RangeRequest can
// carry. Zero means "no bound", which is how the wire spells an unset field.
//
// etcd filters before it sorts and limits, and the order matters: these bounds
// are how a client asks for "the newest key created no later than revision N",
// which is the query clientv3's waitDeletes issues while waiting its turn for a
// lock. Filtering after a limit would answer from the wrong candidates.
func filterByRevisionBounds(
	req *etcdserverpb.RangeRequest,
	kvs []*mvccpb.KeyValue,
) []*mvccpb.KeyValue {
	bounds := revisionBoundsOf(req)
	if bounds.unset() {
		return kvs
	}

	out := kvs[:0]

	for _, kv := range kvs {
		if bounds.admits(kv) {
			out = append(out, kv)
		}
	}

	return out
}

// revisionBounds is the four-sided predicate a RangeRequest can carry. Zero on
// any side means that side is open, which is how the wire spells an unset field.
type revisionBounds struct {
	minCreate, maxCreate int64
	minMod, maxMod       int64
}

func revisionBoundsOf(req *etcdserverpb.RangeRequest) revisionBounds {
	return revisionBounds{
		minCreate: req.GetMinCreateRevision(),
		maxCreate: req.GetMaxCreateRevision(),
		minMod:    req.GetMinModRevision(),
		maxMod:    req.GetMaxModRevision(),
	}
}

func (b revisionBounds) unset() bool {
	return b.minCreate == 0 && b.maxCreate == 0 && b.minMod == 0 && b.maxMod == 0
}

func (b revisionBounds) admits(kv *mvccpb.KeyValue) bool {
	create, mod := kv.GetCreateRevision(), kv.GetModRevision()

	return withinBound(create, b.minCreate, b.maxCreate) && withinBound(mod, b.minMod, b.maxMod)
}

func withinBound(v, low, high int64) bool {
	if low > 0 && v < low {
		return false
	}

	return high == 0 || v <= high
}

// rangeOpts translates a RangeRequest into the usecase's options.
//
// A sorted range deliberately drops the limit on the way down: the store cannot
// apply it without changing which keys come back (see buildRangeResponse), so
// the full match set is fetched and the limit is applied after sorting. The
// unsorted case keeps pushing the limit down, where it still saves the scan.
func rangeOpts(req *etcdserverpb.RangeRequest) configuc.KVRangeOpts {
	opts := configuc.KVRangeOpts{
		Limit:    req.GetLimit(),
		Revision: req.GetRevision(),
		// Sorting by value needs the values even when the response carries
		// none, as in etcd; buildRangeResponse drops them after the sort.
		KeysOnly:   req.GetKeysOnly() && req.GetSortTarget() != etcdserverpb.RangeRequest_VALUE,
		TotalCount: true,
	}

	// Revision bounds disqualify a pushed-down limit for the same reason a sort
	// does: the store would count keys that the filter is about to drop.
	if req.GetSortOrder() != etcdserverpb.RangeRequest_NONE || hasRevisionBounds(req) {
		opts.Limit = 0
	}

	return opts
}

func hasRevisionBounds(req *etcdserverpb.RangeRequest) bool {
	return req.GetMinCreateRevision() > 0 ||
		req.GetMaxCreateRevision() > 0 ||
		req.GetMinModRevision() > 0 ||
		req.GetMaxModRevision() > 0
}

// putOp decodes a PutRequest into the usecase's Put, for a plain Put and for a
// Put inside a Txn alike. It rejects the two flag combinations etcd rejects
// before touching the store: ignore_value with a value, ignore_lease with a
// lease.
func putOp(ref domain.KeyRef, req *etcdserverpb.PutRequest) (configuc.KVPutOp, error) {
	if req.GetIgnoreValue() && len(req.GetValue()) != 0 {
		return configuc.KVPutOp{}, rpctypes.ErrGRPCValueProvided
	}

	if req.GetIgnoreLease() && req.GetLease() != 0 {
		return configuc.KVPutOp{}, rpctypes.ErrGRPCLeaseProvided
	}

	return configuc.KVPutOp{
		Namespace:   ref.Namespace,
		Path:        ref.Path,
		Value:       req.GetValue(),
		IgnoreValue: req.GetIgnoreValue(),
		Lease:       putLease(req),
	}, nil
}

// putLease carries a PutRequest's two lease fields across to the usecase
// unchanged. They stay separate all the way down because on the wire, lease 0
// with ignore_lease set and lease 0 without it mean different things.
func putLease(req *etcdserverpb.PutRequest) domain.LeaseAssignment {
	return domain.LeaseAssignment{ID: req.GetLease(), Ignore: req.GetIgnoreLease()}
}

func sortKVs(
	kvs []*mvccpb.KeyValue,
	order etcdserverpb.RangeRequest_SortOrder,
	target etcdserverpb.RangeRequest_SortTarget,
) {
	if order == etcdserverpb.RangeRequest_NONE {
		return
	}

	less := func(i, j int) bool {
		switch target {
		case etcdserverpb.RangeRequest_VERSION:
			return kvs[i].GetVersion() < kvs[j].GetVersion()
		case etcdserverpb.RangeRequest_CREATE:
			return kvs[i].GetCreateRevision() < kvs[j].GetCreateRevision()
		case etcdserverpb.RangeRequest_MOD:
			return kvs[i].GetModRevision() < kvs[j].GetModRevision()
		case etcdserverpb.RangeRequest_VALUE:
			return bytes.Compare(kvs[i].GetValue(), kvs[j].GetValue()) < 0
		default:
			return bytes.Compare(kvs[i].GetKey(), kvs[j].GetKey()) < 0
		}
	}

	if order == etcdserverpb.RangeRequest_DESCEND {
		orig := less
		less = func(i, j int) bool { return orig(j, i) }
	}

	sort.SliceStable(kvs, less)
}

func newHeader(rev int64) *etcdserverpb.ResponseHeader {
	return &etcdserverpb.ResponseHeader{
		ClusterId: clusterID,
		MemberId:  memberID,
		Revision:  rev,
		RaftTerm:  raftTerm,
	}
}

// toKVStatus maps a repo error to a gRPC status appropriate for an etcd
// client. Lock errors are normalized to a uniform "config %q is locked"
// message regardless of whether the underlying cause was a config or
// namespace lock — etcd has no concept of namespace, and clients should
// only need to react to FailedPrecondition with a path. This does NOT cover
// the full error taxonomy handler/v2/errors.go's ToConnectError maps for
// ConnectRPC (NotFound/AlreadyExists/Forbidden/VersionConflict etc.) — only
// the two kinds PutKey/DeleteRangeKeys can actually produce today. A future
// domain error introduced on this path needs its own case here; the two
// classifiers are not unified.
//
// Anything it does not recognise is a server fault: the client gets Internal
// with the operation only, and the cause, which can carry storage details,
// goes to the server log.
func toKVStatus(ctx context.Context, err error, op, path string) error {
	// A Txn fails as a whole when one of its ranges asks for a revision the
	// store cannot answer.
	if revErr := revisionError(err); revErr != nil {
		return revErr
	}

	if errors.Is(err, domain.ErrLocked) {
		return status.Errorf(codes.FailedPrecondition, "%s: config %q is locked", op, path)
	}

	// ignore_value or ignore_lease on a key that does not exist.
	if errors.Is(err, domain.ErrKeyNotFound) {
		return rpctypes.ErrGRPCKeyNotFound
	}

	// A lease that does not exist, or has expired and is only waiting for
	// the sweep: etcd has already revoked such a lease, so both read as not
	// found — the same mapping the Lease server uses.
	if errors.Is(err, domain.ErrLeaseNotFound) || errors.Is(err, domain.ErrLeaseExpired) {
		return rpctypes.ErrGRPCLeaseNotFound
	}

	// Schema-validation rejection specifically mirrors ToConnectError's
	// CodeInvalidArgument mapping for the same domain.SchemaValidationError,
	// so a rejected write reads as "your data is invalid", not "we broke".
	// A key the storage refuses to hold (a NUL byte, or too long to file its
	// revision records under) is the client's to fix as well.
	if domain.IsSchemaValidationError(err) || domain.IsValidationError(err) {
		return status.Errorf(codes.InvalidArgument, "%s: %v", op, err)
	}

	slog.ErrorContext(ctx, "etcd kv request failed", "op", op, "error", err)

	return status.Errorf(codes.Internal, "%s: internal error", op)
}

func (s *KVServer) checkAccess(ctx context.Context, ref domain.KeyRef, action domain.Action) error {
	return authorizeKey(ctx, s.authz, ref, action)
}
