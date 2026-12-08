package etcdv3

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
)

// stubRepo is a minimal MaintenanceRepo for stub tests.
type stubRepo struct {
	rev int64
	err error
}

func (s *stubRepo) CurrentRevisionValue(_ context.Context) (int64, error) {
	return s.rev, s.err
}

func TestMaintenance_Alarm_ReturnsEmpty(t *testing.T) {
	t.Parallel()

	m := NewMaintenanceServer(&stubRepo{rev: 7}, nil, nil, nil, prodAuthz())

	resp, err := m.Alarm(authDisabledCtx(t), &etcdserverpb.AlarmRequest{})
	require.NoError(t, err)
	require.NotNil(t, resp.GetHeader())
	assert.Equal(t, int64(7), resp.GetHeader().GetRevision())
	assert.Empty(t, resp.GetAlarms())
}

func TestCluster_MemberList(t *testing.T) {
	t.Parallel()

	c := NewClusterServer(&stubRepo{rev: 3}, prodAuthz(), []string{"http://elara:2379"})

	resp, err := c.MemberList(authDisabledCtx(t), &etcdserverpb.MemberListRequest{})
	require.NoError(t, err)

	require.Len(t, resp.GetMembers(), 1)
	assert.Equal(t, memberID, resp.GetMembers()[0].GetID())
	assert.Equal(t, "elara", resp.GetMembers()[0].GetName())
	assert.NotEmpty(t, resp.GetMembers()[0].GetClientURLs())
	assert.Equal(t, int64(3), resp.GetHeader().GetRevision())
}
