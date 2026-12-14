package etcdv3

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"google.golang.org/protobuf/proto"
)

// fragmentView is the part of a sent WatchResponse fragmentingSend decides.
// Header and events are compared by pointer: fragments must carry the
// originals, not copies.
type fragmentView struct {
	Header          *etcdserverpb.ResponseHeader
	WatchID         int64
	Created         bool
	Canceled        bool
	CompactRevision int64
	CancelReason    string
	Fragment        bool
	Events          []*mvccpb.Event
}

func viewOf(resp *etcdserverpb.WatchResponse) fragmentView {
	return fragmentView{
		Header:          resp.GetHeader(),
		WatchID:         resp.GetWatchId(),
		Created:         resp.GetCreated(),
		Canceled:        resp.GetCanceled(),
		CompactRevision: resp.GetCompactRevision(),
		CancelReason:    resp.GetCancelReason(),
		Fragment:        resp.GetFragment(),
		Events:          resp.GetEvents(),
	}
}

// newPutEvents builds n PUT events of the same encoded size: one-letter keys
// and valueLen-byte values. Every subtest builds its own, since proto.Size
// writes the messages' size caches.
func newPutEvents(t *testing.T, n, valueLen int) []*mvccpb.Event {
	t.Helper()

	events := make([]*mvccpb.Event, 0, n)
	for i := range n {
		events = append(events, &mvccpb.Event{
			Type: mvccpb.PUT,
			Kv: &mvccpb.KeyValue{
				Key:            []byte{'/', byte('a' + i)},
				Value:          []byte(strings.Repeat("v", valueLen)),
				CreateRevision: 5, ModRevision: 5, Version: 1,
			},
		})
	}

	return events
}

func TestFragmentingSend(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		events   int
		valueLen int
		// limit returns maxBytes from fragSize(k): the size of a fragment
		// response holding k events.
		limit   func(fragSize func(k int) int) int
		sendErr error
		// wantSame: the response is sent as is, not rebuilt.
		wantSame bool
		// wantGroups lists the event indices of each fragment sent, in order.
		wantGroups [][]int
		wantErr    string
	}{
		{
			name:     "under the limit is sent unchanged",
			events:   3,
			valueLen: 1,
			limit:    func(func(int) int) int { return 1 << 20 },
			wantSame: true,
		},
		{
			name:     "a single event over the limit is not split",
			events:   1,
			valueLen: 100,
			limit:    func(fragSize func(int) int) int { return fragSize(1) / 2 },
			wantSame: true,
		},
		{
			name:     "no events over the limit is sent unchanged",
			events:   0,
			valueLen: 0,
			limit:    func(func(int) int) int { return 1 },
			wantSame: true,
		},
		{
			name:       "each event over half the limit gets a fragment of its own",
			events:     3,
			valueLen:   100,
			limit:      func(fragSize func(int) int) int { return fragSize(1) + 1 },
			wantGroups: [][]int{{0}, {1}, {2}},
		},
		{
			name:       "a fragment takes events while it stays under the limit",
			events:     4,
			valueLen:   100,
			limit:      func(fragSize func(int) int) int { return fragSize(2) + 1 },
			wantGroups: [][]int{{0, 1}, {2, 3}},
		},
		{
			name:       "a fragment reaching the limit drops its last event",
			events:     3,
			valueLen:   100,
			limit:      func(fragSize func(int) int) int { return fragSize(2) },
			wantGroups: [][]int{{0}, {1}, {2}},
		},
		{
			name:       "a send error stops the fragments",
			events:     3,
			valueLen:   100,
			limit:      func(fragSize func(int) int) int { return fragSize(1) + 1 },
			sendErr:    errors.New("stream closed"),
			wantGroups: [][]int{{0}},
			wantErr:    "stream closed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			header := newHeader(5)
			events := newPutEvents(t, tt.events, tt.valueLen)
			resp := &etcdserverpb.WatchResponse{
				Header: header, WatchId: 3, CompactRevision: 2, Events: events,
			}

			fragSize := func(k int) int {
				return proto.Size(&etcdserverpb.WatchResponse{
					Header: header, WatchId: 3, CompactRevision: 2, Fragment: true, Events: events[:k],
				})
			}

			var sent []*etcdserverpb.WatchResponse

			send := fragmentingSend(func(r *etcdserverpb.WatchResponse) error {
				sent = append(sent, r)

				return tt.sendErr
			}, tt.limit(fragSize))

			err := send(resp)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}

			if tt.wantSame {
				require.Len(t, sent, 1)
				assert.Same(t, resp, sent[0])
				assert.False(t, sent[0].GetFragment())

				return
			}

			// Every fragment but the last of the whole response is flagged; a
			// send error cuts the sequence short before that last one.
			want := make([]fragmentView, 0, len(tt.wantGroups))
			for i, group := range tt.wantGroups {
				groupEvents := make([]*mvccpb.Event, 0, len(group))
				for _, idx := range group {
					groupEvents = append(groupEvents, events[idx])
				}

				last := tt.wantErr == "" && i == len(tt.wantGroups)-1
				want = append(want, fragmentView{
					Header: header, WatchID: 3, CompactRevision: 2, Fragment: !last, Events: groupEvents,
				})
			}

			got := make([]fragmentView, 0, len(sent))
			for _, r := range sent {
				got = append(got, viewOf(r))
			}

			assert.Equal(t, want, got)
		})
	}
}
