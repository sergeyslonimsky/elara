package etcdv3

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
)

func TestNextChunkLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		last     int64
		lastSize int
		want     int64
	}{
		{name: "small chunk doubles", last: 10, lastSize: 100, want: 20},
		{name: "just under half the target doubles", last: 10, lastSize: rangeStreamTargetBytes/2 - 1, want: 20},
		{name: "half the target is unchanged", last: 10, lastSize: rangeStreamTargetBytes / 2, want: 10},
		{name: "the target is unchanged", last: 10, lastSize: rangeStreamTargetBytes, want: 10},
		{name: "twice the target is unchanged", last: 10, lastSize: rangeStreamTargetBytes * 2, want: 10},
		{name: "just over twice the target halves", last: 10, lastSize: rangeStreamTargetBytes*2 + 1, want: 5},
		{name: "halving one key stays at one", last: 1, lastSize: rangeStreamTargetBytes*2 + 1, want: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, nextChunkLimit(tt.last, tt.lastSize))
		})
	}
}

func TestIsKeyOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		order  etcdserverpb.RangeRequest_SortOrder
		target etcdserverpb.RangeRequest_SortTarget
		want   bool
	}{
		{name: "no sort", order: etcdserverpb.RangeRequest_NONE, target: etcdserverpb.RangeRequest_KEY, want: true},
		{
			name:   "no sort ignores the target",
			order:  etcdserverpb.RangeRequest_NONE,
			target: etcdserverpb.RangeRequest_VALUE,
			want:   true,
		},
		{
			name:   "ascending by key",
			order:  etcdserverpb.RangeRequest_ASCEND,
			target: etcdserverpb.RangeRequest_KEY,
			want:   true,
		},
		{
			name:   "descending by key",
			order:  etcdserverpb.RangeRequest_DESCEND,
			target: etcdserverpb.RangeRequest_KEY,
		},
		{
			name:   "ascending by mod revision",
			order:  etcdserverpb.RangeRequest_ASCEND,
			target: etcdserverpb.RangeRequest_MOD,
		},
		{
			name:   "ascending by version",
			order:  etcdserverpb.RangeRequest_ASCEND,
			target: etcdserverpb.RangeRequest_VERSION,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, isKeyOrder(tt.order, tt.target))
		})
	}
}
