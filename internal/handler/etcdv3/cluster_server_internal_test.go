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
	urls := []string{"http://elara-0.elara.prod.svc:2379", "https://etcd.example.com"}
	s := NewClusterServer(repo, etcdauthz.New(tokenscope.New(), nil), urls)

	repo.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(100), nil).Times(2)

	resp, err := s.MemberList(authDisabledCtx(t), &etcdserverpb.MemberListRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(100), resp.GetHeader().GetRevision())
	require.Len(t, resp.GetMembers(), 1)
	assert.Equal(t, "elara", resp.GetMembers()[0].GetName())
	assert.Equal(t, urls, resp.GetMembers()[0].GetClientURLs(), "the configured URLs, not localhost")

	resp.GetMembers()[0].ClientURLs[0] = "mutated"
	again, err := s.MemberList(authDisabledCtx(t), &etcdserverpb.MemberListRequest{})
	require.NoError(t, err)
	assert.Equal(t, urls[0], again.GetMembers()[0].GetClientURLs()[0], "a response cannot alter the server's list")
}
