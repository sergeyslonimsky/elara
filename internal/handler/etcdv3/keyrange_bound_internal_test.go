package etcdv3

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestInvalidRange_NamesTheBadBound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		key         []byte
		rangeEnd    []byte
		wantBound   string
		wantMessage string
	}{
		{
			name: "undecodable single key", key: []byte("bad"),
			wantBound: boundKey, wantMessage: `invalid key encoding: "bad"`,
		},
		{
			name: "undecodable start", key: []byte("ns/a"), rangeEnd: []byte("/ns/z"),
			wantBound: boundKey, wantMessage: `invalid key encoding: "ns/a"`,
		},
		{
			name: "bare slash range_end", key: []byte("/ns/a"), rangeEnd: []byte("/"),
			wantBound: boundRangeEnd, wantMessage: `invalid range_end encoding: "/"`,
		},
		{
			name: "range_end below slash", key: []byte("/ns/a"), rangeEnd: []byte("."),
			wantBound: boundRangeEnd, wantMessage: `invalid range_end encoding: "."`,
		},
		{
			name: "start before every key with a bad range_end", key: []byte{0}, rangeEnd: []byte("//x"),
			wantBound: boundRangeEnd, wantMessage: `invalid range_end encoding: "//x"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, ok := parseKeyRange(tt.key, tt.rangeEnd)
			assert.False(t, ok, "the pair is rejected")

			bound, _ := rejectedBound(tt.key, tt.rangeEnd)
			assert.Equal(t, tt.wantBound, bound)

			err := invalidRange(tt.key, tt.rangeEnd)
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
			assert.Equal(t, tt.wantMessage, status.Convert(err).Message())
		})
	}
}

func TestInvalidRange_EmptyKeyIsEtcdsEmptyKeyError(t *testing.T) {
	t.Parallel()

	assert.Equal(t, rpctypes.ErrGRPCEmptyKey, invalidRange(nil, []byte{0}))
}
