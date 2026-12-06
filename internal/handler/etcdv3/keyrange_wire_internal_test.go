package etcdv3

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestParseKeyRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		key           []byte
		rangeEnd      []byte
		wantStart     domain.KeyRef
		wantEnd       domain.KeyRef
		wantOK        bool
		wantSingle    bool
		wantUnbounded bool
		wantFull      bool
	}{
		{
			name:       "single key",
			key:        []byte("/default/foo"),
			wantStart:  domain.KeyRef{Namespace: "default", Path: "/foo"},
			wantOK:     true,
			wantSingle: true,
		},
		{
			name:       "single bare namespace key",
			key:        []byte("/default"),
			wantStart:  domain.KeyRef{Namespace: "default", Path: "/"},
			wantOK:     true,
			wantSingle: true,
		},
		{
			name:          "scan all (range_end=\\0)",
			key:           []byte("/default/"),
			rangeEnd:      []byte{0},
			wantStart:     domain.KeyRef{Namespace: "default", Path: "/"},
			wantOK:        true,
			wantUnbounded: true,
		},
		{
			name:      "prefix range within namespace",
			key:       []byte("/default/"),
			rangeEnd:  []byte("/default0"), // prefix end byte 0x2f+1 = 0x30
			wantStart: domain.KeyRef{Namespace: "default", Path: "/"},
			wantEnd:   domain.KeyRef{Namespace: "default0", Path: "/"},
			wantOK:    true,
		},
		{
			name:      "explicit bounded range",
			key:       []byte("/ns/a"),
			rangeEnd:  []byte("/ns/z"),
			wantStart: domain.KeyRef{Namespace: "ns", Path: "/a"},
			wantEnd:   domain.KeyRef{Namespace: "ns", Path: "/z"},
			wantOK:    true,
		},
		{
			name:      "bare namespace start",
			key:       []byte("/ns"),
			rangeEnd:  []byte("/ns0"),
			wantStart: domain.KeyRef{Namespace: "ns", Path: "/"},
			wantEnd:   domain.KeyRef{Namespace: "ns0", Path: "/"},
			wantOK:    true,
		},
		{
			name:   "invalid key",
			key:    []byte("bad"),
			wantOK: false,
		},
		{
			name:     "range_end with empty namespace",
			key:      []byte("/ns/x"),
			rangeEnd: []byte("//x"),
			wantOK:   false,
		},
		{
			name:          "slash prefix is a full scan",
			key:           []byte("/"),
			rangeEnd:      []byte("0"), // clientv3 Get("/", WithPrefix())
			wantOK:        true,
			wantUnbounded: true,
			wantFull:      true,
		},
		{
			name:          "empty key prefix is a full scan",
			key:           []byte{0},
			rangeEnd:      []byte{0}, // clientv3 Get("", WithPrefix()) and Get("", WithFromKey())
			wantOK:        true,
			wantUnbounded: true,
			wantFull:      true,
		},
		{
			name:          "slash from-key is a full scan",
			key:           []byte("/"),
			rangeEnd:      []byte{0},
			wantOK:        true,
			wantUnbounded: true,
			wantFull:      true,
		},
		{
			name:     "start below slash bounded by namespace prefix end",
			key:      []byte{0},
			rangeEnd: []byte("/prod0"),
			wantEnd:  domain.KeyRef{Namespace: "prod0", Path: "/"},
			wantOK:   true,
		},
		{
			name:          "range_end above slash runs to the end",
			key:           []byte("/ns/x"),
			rangeEnd:      []byte("bad"),
			wantStart:     domain.KeyRef{Namespace: "ns", Path: "/x"},
			wantOK:        true,
			wantUnbounded: true,
		},
		{
			name:     "empty start with range_end invalid",
			key:      []byte(""),
			rangeEnd: []byte{0},
			wantOK:   false,
		},
		{
			name:   "slash single key invalid",
			key:    []byte("/"),
			wantOK: false,
		},
		{
			name:   "empty single key invalid",
			key:    []byte(""),
			wantOK: false,
		},
		{
			name:     "empty start with bounded range_end invalid",
			key:      []byte(""),
			rangeEnd: []byte("/ns/z"),
			wantOK:   false,
		},
		{
			name:     "start without leading slash above slash invalid",
			key:      []byte("ns/a"),
			rangeEnd: []byte{0},
			wantOK:   false,
		},
		{
			name:     "range_end below slash other than NUL invalid",
			key:      []byte("/ns/a"),
			rangeEnd: []byte("\x01"),
			wantOK:   false,
		},
		{
			name:     "range_end of bare slash invalid",
			key:      []byte("/ns/a"),
			rangeEnd: []byte("/"),
			wantOK:   false,
		},
		{
			name:      "bare namespace range_end",
			key:       []byte("/a/x"),
			rangeEnd:  []byte("/b"),
			wantStart: domain.KeyRef{Namespace: "a", Path: "/x"},
			wantEnd:   domain.KeyRef{Namespace: "b", Path: "/"},
			wantOK:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kr, ok := parseKeyRange(tc.key, tc.rangeEnd)
			assert.Equal(t, tc.wantOK, ok)

			if !tc.wantOK {
				assert.False(t, kr.IsValid(), "a rejected pair yields no usable range")

				return
			}

			assert.True(t, kr.IsValid())
			assert.Equal(t, tc.wantStart, kr.Start())

			end, bounded := kr.End()
			assert.Equal(t, tc.wantEnd, end)
			assert.Equal(t, !tc.wantSingle && !tc.wantUnbounded, bounded, "bounded")
			assert.Equal(t, tc.wantSingle, kr.IsSingle(), "single key")
			assert.Equal(t, tc.wantUnbounded, kr.IsUnbounded(), "unbounded")
			assert.Equal(t, tc.wantFull, kr.IsFull(), "full")
		})
	}
}
