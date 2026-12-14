package config_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/usecase/config"
)

func TestService_RangeQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		opts     config.KVRangeOpts
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     config.KVRangeResult
	}{
		{
			name: "revision 0 reads the current state",
			opts: config.KVRangeOpts{Limit: 1},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9, Compacted: 4}, nil)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/a.json"), int64(1), int64(0), false).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json"}}, true, nil)
			},
			want: config.KVRangeResult{
				KVs:      []*domain.KVPair{{Namespace: "prod", Path: "/a.json"}},
				Revision: 9,
				More:     true,
				Count:    1,
			},
		},
		{
			name: "total count counts the whole range when the limit cut it short",
			opts: config.KVRangeOpts{Limit: 1, Revision: 7, TotalCount: true},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9, Compacted: 4}, nil)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/a.json"), int64(1), int64(7), false).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json"}}, true, nil)
				m.kv.EXPECT().CountRange(gomock.Any(), prodKey("/a.json"), int64(7)).Return(int64(3), nil)
			},
			want: config.KVRangeResult{
				KVs:      []*domain.KVPair{{Namespace: "prod", Path: "/a.json"}},
				Revision: 9,
				More:     true,
				Count:    3,
			},
		},
		{
			name: "total count does not count again when nothing was cut off",
			opts: config.KVRangeOpts{Limit: 5, TotalCount: true},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9}, nil)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/a.json"), int64(5), int64(0), false).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json"}}, false, nil)
			},
			want: config.KVRangeResult{
				KVs:      []*domain.KVPair{{Namespace: "prod", Path: "/a.json"}},
				Revision: 9,
				Count:    1,
			},
		},
		{
			name: "a count error is returned",
			opts: config.KVRangeOpts{Limit: 1, TotalCount: true},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9}, nil)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/a.json"), int64(1), int64(0), false).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json"}}, true, nil)
				m.kv.EXPECT().
					CountRange(gomock.Any(), prodKey("/a.json"), int64(0)).
					Return(int64(0), errors.New("db error"))
			},
			wantErr: "range: count range: db error",
		},
		{
			name: "the current revision is readable",
			opts: config.KVRangeOpts{Revision: 9},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9, Compacted: 4}, nil)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/a.json"), int64(0), int64(9), false).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json", ModRevision: 9}}, false, nil)
			},
			want: config.KVRangeResult{
				KVs:      []*domain.KVPair{{Namespace: "prod", Path: "/a.json", ModRevision: 9}},
				Revision: 9,
				Count:    1,
			},
		},
		{
			name: "the compacted revision itself is readable and the header is the current one",
			opts: config.KVRangeOpts{Revision: 4, KeysOnly: true},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9, Compacted: 4}, nil)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/a.json"), int64(0), int64(4), true).
					Return([]*domain.KVPair{{Namespace: "prod", Path: "/a.json", ModRevision: 3}}, false, nil)
			},
			want: config.KVRangeResult{
				KVs:      []*domain.KVPair{{Namespace: "prod", Path: "/a.json", ModRevision: 3}},
				Revision: 9,
				Count:    1,
			},
		},
		{
			name: "a revision above the current one is in the future",
			opts: config.KVRangeOpts{Revision: 10},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9, Compacted: 4}, nil)
			},
			errIs:   domain.ErrFutureRevision,
			wantErr: "range: revision 10, current 9: revision is in the future",
		},
		{
			name: "a revision below the compacted one is unavailable",
			opts: config.KVRangeOpts{Revision: 3},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9, Compacted: 4}, nil)
			},
			errIs:   domain.ErrRevisionUnavailable,
			wantErr: "range: revision 3, compacted 4: revision is no longer available",
		},
		{
			name: "a revision bounds error is returned",
			opts: config.KVRangeOpts{},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{}, errors.New("db error"))
			},
			wantErr: "range: revision bounds: db error",
		},
		{
			name: "a range query error is returned",
			opts: config.KVRangeOpts{},
			mockFunc: func(m mocks) {
				expectReadTx(m, nil)
				m.kv.EXPECT().
					RevisionBounds(gomock.Any()).
					Return(domain.RevisionBounds{Current: 9}, nil)
				m.kv.EXPECT().
					RangeQuery(gomock.Any(), prodKey("/a.json"), int64(0), int64(0), false).
					Return(nil, false, errors.New("db error"))
			},
			wantErr: "range: range query: db error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			tt.mockFunc(m)

			got, err := svc.RangeQuery(t.Context(), prodKey("/a.json"), tt.opts)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
