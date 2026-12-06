package etcdv3

import (
	"context"

	"go.etcd.io/etcd/api/v3/etcdserverpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

type ClusterServer struct {
	etcdserverpb.UnimplementedClusterServer

	repo  MaintenanceRepo
	authz Authorizer
}

func NewClusterServer(repo MaintenanceRepo, authz Authorizer) *ClusterServer {
	return &ClusterServer{repo: repo, authz: authz}
}

func (s *ClusterServer) MemberList(
	ctx context.Context,
	_ *etcdserverpb.MemberListRequest,
) (*etcdserverpb.MemberListResponse, error) {
	if err := authorizeOperation(ctx, s.authz, domain.EtcdOpMemberList); err != nil {
		return nil, err
	}

	rev, _ := s.repo.CurrentRevisionValue(ctx)

	return &etcdserverpb.MemberListResponse{
		Header: newHeader(rev),
		Members: []*etcdserverpb.Member{
			{
				ID:         memberID,
				Name:       "elara",
				PeerURLs:   []string{},
				ClientURLs: []string{"http://localhost:2379"},
			},
		},
	}, nil
}
