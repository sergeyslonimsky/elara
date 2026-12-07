package etcdv3

import (
	"context"
	"errors"
	"log/slog"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sergeyslonimsky/elara/internal/domain"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

//go:generate mockgen -destination=mocks/mock_maintenance.go -package=etcdv3_mock . MaintenanceRepo
//go:generate mockgen -destination=mocks/maintenance_server_mock.go -package=etcdv3_mock -source=maintenance_server.go -exclude_interfaces=MaintenanceRepo

// MaintenanceRepo exposes the minimum needed for Status responses.
type MaintenanceRepo interface {
	CurrentRevisionValue(ctx context.Context) (int64, error)
}

// kvHasher hashes the key space for HashKV.
type kvHasher interface {
	HashKV(ctx context.Context, revision int64) (configuc.KVHash, error)
}

type MaintenanceServer struct {
	etcdserverpb.UnimplementedMaintenanceServer

	repo   MaintenanceRepo
	hasher kvHasher
	authz  Authorizer
}

type MaintenanceOption func(*MaintenanceServer)

// WithHashKV serves HashKV with hasher. Without it HashKV is Unimplemented.
func WithHashKV(hasher kvHasher) MaintenanceOption {
	return func(s *MaintenanceServer) {
		s.hasher = hasher
	}
}

func NewMaintenanceServer(repo MaintenanceRepo, authz Authorizer, opts ...MaintenanceOption) *MaintenanceServer {
	s := &MaintenanceServer{repo: repo, authz: authz}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

func (s *MaintenanceServer) Status(
	ctx context.Context,
	_ *etcdserverpb.StatusRequest,
) (*etcdserverpb.StatusResponse, error) {
	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpMaintenanceStatus); err != nil {
		return nil, err
	}

	rev, _ := s.repo.CurrentRevisionValue(ctx)

	return &etcdserverpb.StatusResponse{
		Header:    newHeader(rev),
		Version:   etcdVersion,
		DbSize:    0, // not tracked — bbolt file size could be exposed later
		Leader:    memberID,
		RaftIndex: uint64(rev),
		RaftTerm:  raftTerm,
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
	if s.hasher == nil {
		return s.UnimplementedMaintenanceServer.HashKV(ctx, req)
	}

	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpHashKV); err != nil {
		return nil, err
	}

	sum, err := s.hasher.HashKV(ctx, req.GetRevision())

	switch {
	case errors.Is(err, domain.ErrFutureRevision):
		return nil, rpctypes.ErrGRPCFutureRev
	case errors.Is(err, domain.ErrRevisionUnavailable):
		return nil, rpctypes.ErrGRPCCompacted
	case err != nil:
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
