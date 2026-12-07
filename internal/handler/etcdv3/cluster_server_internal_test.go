package etcdv3

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.uber.org/mock/gomock"

	mocketcd "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

func TestClusterServer_MemberList(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	repo := mocketcd.NewMockMaintenanceRepo(ctrl)
	s := NewClusterServer(repo, etcdauthz.New(tokenscope.New(), nil))

	repo.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(100), nil)

	resp, err := s.MemberList(authDisabledCtx(t), &etcdserverpb.MemberListRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(100), resp.GetHeader().GetRevision())
	require.Len(t, resp.GetMembers(), 1)
	assert.Equal(t, "elara", resp.GetMembers()[0].GetName())
}
