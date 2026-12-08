package etcdv3

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/version"
	"go.uber.org/mock/gomock"

	mocketcd "github.com/sergeyslonimsky/elara/internal/handler/etcdv3/mocks"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

func TestMaintenanceServer_Status(t *testing.T) {
	t.Parallel()

	errBoom := errors.New("boom")

	tests := []struct {
		name     string
		mockFunc func(repo *mocketcd.MockMaintenanceRepo, stats *mocketcd.MockdbStats)
		want     *etcdserverpb.StatusResponse
	}{
		{
			name: "reports revision, database size and version",
			mockFunc: func(repo *mocketcd.MockMaintenanceRepo, stats *mocketcd.MockdbStats) {
				repo.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(200), nil)
				stats.EXPECT().Stats(gomock.Any()).Return(storage.Stats{Size: 65536, SizeInUse: 49152}, nil)
			},
			want: &etcdserverpb.StatusResponse{
				Header:           newHeader(200),
				Version:          version.Version,
				DbSize:           65536,
				DbSizeInUse:      49152,
				Leader:           memberID,
				RaftIndex:        200,
				RaftAppliedIndex: 200,
				RaftTerm:         raftTerm,
				StorageVersion:   version.Cluster(version.Version) + ".0",
				DowngradeInfo:    &etcdserverpb.DowngradeInfo{},
			},
		},
		{
			name: "database size unavailable leaves the size zero",
			mockFunc: func(repo *mocketcd.MockMaintenanceRepo, stats *mocketcd.MockdbStats) {
				repo.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(7), nil)
				stats.EXPECT().Stats(gomock.Any()).Return(storage.Stats{}, errBoom)
			},
			want: &etcdserverpb.StatusResponse{
				Header:           newHeader(7),
				Version:          version.Version,
				Leader:           memberID,
				RaftIndex:        7,
				RaftAppliedIndex: 7,
				RaftTerm:         raftTerm,
				StorageVersion:   version.Cluster(version.Version) + ".0",
				DowngradeInfo:    &etcdserverpb.DowngradeInfo{},
			},
		},
		{
			name: "revision unavailable leaves the indexes zero",
			mockFunc: func(repo *mocketcd.MockMaintenanceRepo, stats *mocketcd.MockdbStats) {
				repo.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(0), errBoom)
				stats.EXPECT().Stats(gomock.Any()).Return(storage.Stats{Size: 4096, SizeInUse: 4096}, nil)
			},
			want: &etcdserverpb.StatusResponse{
				Header:         newHeader(0),
				Version:        version.Version,
				DbSize:         4096,
				DbSizeInUse:    4096,
				Leader:         memberID,
				RaftTerm:       raftTerm,
				StorageVersion: version.Cluster(version.Version) + ".0",
				DowngradeInfo:  &etcdserverpb.DowngradeInfo{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			repo := mocketcd.NewMockMaintenanceRepo(ctrl)
			stats := mocketcd.NewMockdbStats(ctrl)
			tt.mockFunc(repo, stats)

			s := NewMaintenanceServer(repo, nil, stats, nil, etcdauthz.New(tokenscope.New(), nil))

			got, err := s.Status(authDisabledCtx(t), &etcdserverpb.StatusRequest{})
			require.NoError(t, err)
			assert.EqualExportedValues(t, tt.want, got)
		})
	}
}

func TestMaintenanceServer_Alarm(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	repo := mocketcd.NewMockMaintenanceRepo(ctrl)
	s := NewMaintenanceServer(repo, nil, nil, nil, etcdauthz.New(tokenscope.New(), nil))

	repo.EXPECT().CurrentRevisionValue(gomock.Any()).Return(int64(42), nil)

	resp, err := s.Alarm(authDisabledCtx(t), &etcdserverpb.AlarmRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(42), resp.GetHeader().GetRevision())
	assert.Empty(t, resp.GetAlarms())
}
