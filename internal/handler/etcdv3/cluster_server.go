package etcdv3

import (
	"context"

	"go.etcd.io/etcd/api/v3/etcdserverpb"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

type ClusterServer struct {
	etcdserverpb.UnimplementedClusterServer

	repo       MaintenanceRepo
	authz      Authorizer
	clientURLs []string
}

// NewClusterServer serves the single synthetic member Elara is. clientURLs are
// the URLs that member advertises — what clientv3's endpoint auto-sync switches
// to, so they must be how clients actually reach the server.
func NewClusterServer(repo MaintenanceRepo, authz Authorizer, clientURLs []string) *ClusterServer {
	return &ClusterServer{repo: repo, authz: authz, clientURLs: clientURLs}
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
				ClientURLs: append([]string(nil), s.clientURLs...),
			},
		},
	}, nil
}
