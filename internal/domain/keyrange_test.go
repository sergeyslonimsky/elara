package domain_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestDecodeKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		key           []byte
		wantNamespace string
		wantPath      string
		wantOK        bool
	}{
		{
			name:          "simple two-segment",
			key:           []byte("/default/foo.json"),
			wantNamespace: "default",
			wantPath:      "/foo.json",
			wantOK:        true,
		},
		{
			name:          "nested path",
			key:           []byte("/prod/services/api.yaml"),
			wantNamespace: "prod",
			wantPath:      "/services/api.yaml",
			wantOK:        true,
		},
		{
			name:          "deeply nested path",
			key:           []byte("/ns/a/b/c/d/file.txt"),
			wantNamespace: "ns",
			wantPath:      "/a/b/c/d/file.txt",
			wantOK:        true,
		},
		{
			name:          "namespace only — no trailing slash",
			key:           []byte("/default"),
			wantNamespace: "default",
			wantPath:      "/",
			wantOK:        true,
		},
		{
			name:          "namespace only — trailing slash",
			key:           []byte("/default/"),
			wantNamespace: "default",
			wantPath:      "/",
			wantOK:        true,
		},
		{
			name:   "empty key",
			key:    []byte{},
			wantOK: false,
		},
		{
			name:   "missing leading slash",
			key:    []byte("default/foo"),
			wantOK: false,
		},
		{
			name:   "only slash — empty namespace",
			key:    []byte("/"),
			wantOK: false,
		},
		{
			name:   "double slash — empty namespace",
			key:    []byte("//foo"),
			wantOK: false,
		},
		{
			name:          "path with special chars",
			key:           []byte("/ns/path with spaces.json"),
			wantNamespace: "ns",
			wantPath:      "/path with spaces.json",
			wantOK:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ref, ok := domain.DecodeKey(tc.key)
			assert.Equal(t, tc.wantOK, ok, "ok mismatch")

			if tc.wantOK {
				assert.Equal(t, tc.wantNamespace, ref.Namespace, "namespace")
				assert.Equal(t, tc.wantPath, ref.Path, "path")
			}
		})
	}
}

func TestEncodeKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		namespace string
		path      string
		want      []byte
	}{
		{
			name:      "simple",
			namespace: "default",
			path:      "/foo.json",
			want:      []byte("/default/foo.json"),
		},
		{
			name:      "nested",
			namespace: "prod",
			path:      "/services/api.yaml",
			want:      []byte("/prod/services/api.yaml"),
		},
		{
			name:      "empty path → root",
			namespace: "ns",
			path:      "",
			want:      []byte("/ns/"),
		},
		{
			name:      "path without leading slash gets one",
			namespace: "ns",
			path:      "foo",
			want:      []byte("/ns/foo"),
		},
		{
			name:      "root path",
			namespace: "default",
			path:      "/",
			want:      []byte("/default/"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := domain.EncodeKey(domain.KeyRef{Namespace: tc.namespace, Path: tc.path})
			assert.True(t, bytes.Equal(tc.want, got), "want=%q got=%q", tc.want, got)
		})
	}
}

func TestDecodeKey_EncodeKey_Roundtrip(t *testing.T) {
	t.Parallel()

	cases := []domain.KeyRef{
		{Namespace: "default", Path: "/foo.json"},
		{Namespace: "prod", Path: "/services/api/config.yaml"},
		{Namespace: "ns", Path: "/a/b/c"},
	}

	for _, tc := range cases {
		encoded := domain.EncodeKey(tc)
		ref, ok := domain.DecodeKey(encoded)
		assert.True(t, ok, "DecodeKey failed for %q", encoded)
		assert.Equal(t, tc, ref)
	}
}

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
	}{
		{
			name:       "single key",
			key:        []byte("/default/foo"),
			rangeEnd:   nil,
			wantStart:  domain.KeyRef{Namespace: "default", Path: "/foo"},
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
			wantEnd:   domain.KeyRef{Namespace: "default", Path: "0"},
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
			name:      "prefix range from inside namespace normalised",
			key:       []byte("/ns/a"),
			rangeEnd:  []byte("/ns0"),
			wantStart: domain.KeyRef{Namespace: "ns", Path: "/a"},
			wantEnd:   domain.KeyRef{Namespace: "ns", Path: "0"},
			wantOK:    true,
		},
		{
			name:      "bare namespace start stays multi-namespace",
			key:       []byte("/ns"),
			rangeEnd:  []byte("/ns0"),
			wantStart: domain.KeyRef{Namespace: "ns", Path: "/"},
			wantEnd:   domain.KeyRef{Namespace: "ns0", Path: "/"},
			wantOK:    true,
		},
		{
			name:     "invalid key",
			key:      []byte("bad"),
			rangeEnd: nil,
			wantOK:   false,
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
		},
		{
			name:          "empty key prefix is a full scan",
			key:           []byte{0},
			rangeEnd:      []byte{0}, // clientv3 Get("", WithPrefix()) and Get("", WithFromKey())
			wantOK:        true,
			wantUnbounded: true,
		},
		{
			name:          "slash from-key is a full scan",
			key:           []byte("/"),
			rangeEnd:      []byte{0},
			wantOK:        true,
			wantUnbounded: true,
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
			name:     "slash single key invalid",
			key:      []byte("/"),
			rangeEnd: nil,
			wantOK:   false,
		},
		{
			name:     "empty single key invalid",
			key:      []byte(""),
			rangeEnd: nil,
			wantOK:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kr, ok := domain.ParseKeyRange(tc.key, tc.rangeEnd)
			assert.Equal(t, tc.wantOK, ok)

			if !tc.wantOK {
				return
			}

			assert.Equal(t, tc.wantStart, kr.Start())

			end, bounded := kr.End()
			assert.Equal(t, tc.wantEnd, end)
			assert.Equal(t, !tc.wantSingle && !tc.wantUnbounded, bounded, "bounded")
			assert.Equal(t, tc.wantSingle, kr.IsSingle(), "single key")
			assert.Equal(t, tc.wantUnbounded, kr.IsUnbounded(), "unbounded")
		})
	}
}
