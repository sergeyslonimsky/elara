package etcdv3

import (
	"context"

	"go.etcd.io/etcd/api/v3/etcdserverpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

//go:generate mockgen -destination=mocks/mock_maintenance.go -package=etcdv3_mock . MaintenanceRepo

// MaintenanceRepo exposes the minimum needed for Status responses.
type MaintenanceRepo interface {
	CurrentRevisionValue(ctx context.Context) (int64, error)
}

type MaintenanceServer struct {
	etcdserverpb.UnimplementedMaintenanceServer

	repo  MaintenanceRepo
	authz Authorizer
}

func NewMaintenanceServer(repo MaintenanceRepo, authz Authorizer) *MaintenanceServer {
	return &MaintenanceServer{repo: repo, authz: authz}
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
