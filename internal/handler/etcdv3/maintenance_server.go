package etcdv3

import (
	"context"
	"log/slog"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

//go:generate mockgen -destination=mocks/maintenance_server_mock.go -package=etcdv3_mock -source=maintenance_server.go

// MaintenanceRepo exposes the minimum needed for Status responses.
type MaintenanceRepo interface {
	CurrentRevisionValue(ctx context.Context) (int64, error)
}

// kvHasher hashes the key space for HashKV.
type kvHasher interface {
	HashKV(ctx context.Context, revision int64) (configuc.KVHash, error)
}

// dbStats reports the database size for Status.
type dbStats interface {
	Stats(ctx context.Context) (storage.Stats, error)
}

type MaintenanceServer struct {
	etcdserverpb.UnimplementedMaintenanceServer

	repo   MaintenanceRepo
	hasher kvHasher
	stats  dbStats
	authz  Authorizer
}

func NewMaintenanceServer(
	repo MaintenanceRepo,
	hasher kvHasher,
	stats dbStats,
	authz Authorizer,
) *MaintenanceServer {
	return &MaintenanceServer{repo: repo, hasher: hasher, stats: stats, authz: authz}
}

// Status describes this single node the way an etcd member describes itself.
// With no raft log behind it, the committed and applied indexes are both the
// current revision. A failure to read the revision or the database size is
// logged and leaves the field zero rather than failing the call: Status is
// what health checks poll, and the node still answers.
func (s *MaintenanceServer) Status(
	ctx context.Context,
	_ *etcdserverpb.StatusRequest,
) (*etcdserverpb.StatusResponse, error) {
	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpMaintenanceStatus); err != nil {
		return nil, err
	}

	rev, err := s.repo.CurrentRevisionValue(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "etcd status: read current revision", "error", err)
	}

	stats, err := s.stats.Stats(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "etcd status: read database size", "error", err)
	}

	return &etcdserverpb.StatusResponse{
		Header:           newHeader(rev),
		Version:          etcdVersion(),
		DbSize:           stats.Size,
		DbSizeInUse:      stats.SizeInUse,
		Leader:           memberID,
		RaftIndex:        uint64(rev),
		RaftAppliedIndex: uint64(rev),
		RaftTerm:         raftTerm,
		StorageVersion:   storageVersion(),
		DowngradeInfo:    &etcdserverpb.DowngradeInfo{},
	}, nil
}

func (s *MaintenanceServer) Alarm(
	ctx context.Context,
	_ *etcdserverpb.AlarmRequest,
) (*etcdserverpb.AlarmResponse, error) {
	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpMaintenanceAlarm); err != nil {
		return nil, err
	}

	rev, _ := s.repo.CurrentRevisionValue(ctx)

	return &etcdserverpb.AlarmResponse{Header: newHeader(rev)}, nil
}

// HashKV hashes the key space at the requested revision (0: the current one).
// Only the current revision is available: an older one answers etcd's
// "compacted" error, as a store compacted up to now would, and compact_revision
// is reported as the hashed revision for the same reason. The hash is Elara's
// own and never equals etcd's for the same data; it is stable across calls and
// changes with any write.
//
//nolint:wrapcheck // gRPC status errors are terminal; wrapping corrupts the status code
func (s *MaintenanceServer) HashKV(
	ctx context.Context,
	req *etcdserverpb.HashKVRequest,
) (*etcdserverpb.HashKVResponse, error) {
	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpHashKV); err != nil {
		return nil, err
	}

	sum, err := s.hasher.HashKV(ctx, req.GetRevision())
	if err != nil {
		if rerr := revisionError(err); rerr != nil {
			return nil, rerr
		}

		slog.ErrorContext(ctx, "etcd hash kv failed", "error", err)

		return nil, status.Error(codes.Internal, "etcdserver: hash kv failed")
	}

	return &etcdserverpb.HashKVResponse{
		Header:          newHeader(sum.Revision),
		Hash:            sum.Hash,
		CompactRevision: sum.Revision,
		HashRevision:    sum.Revision,
	}, nil
}
