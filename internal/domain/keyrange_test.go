package domain_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

	tests := []struct {
		name string
		ref  domain.KeyRef
		want domain.KeyRef
	}{
		{
			name: "simple",
			ref:  domain.KeyRef{Namespace: "default", Path: "/foo.json"},
			want: domain.KeyRef{Namespace: "default", Path: "/foo.json"},
		},
		{
			name: "nested",
			ref:  domain.KeyRef{Namespace: "prod", Path: "/services/api/config.yaml"},
			want: domain.KeyRef{Namespace: "prod", Path: "/services/api/config.yaml"},
		},
		{
			name: "root",
			ref:  domain.KeyRef{Namespace: "ns", Path: "/"},
			want: domain.KeyRef{Namespace: "ns", Path: "/"},
		},
		{
			name: "trailing slash kept",
			ref:  domain.KeyRef{Namespace: "ns", Path: "/a/"},
			want: domain.KeyRef{Namespace: "ns", Path: "/a/"},
		},
		{
			name: "double slash in path kept",
			ref:  domain.KeyRef{Namespace: "ns", Path: "//a"},
			want: domain.KeyRef{Namespace: "ns", Path: "//a"},
		},
		{
			name: "dashed namespace",
			ref:  domain.KeyRef{Namespace: "ns-x", Path: "/a"},
			want: domain.KeyRef{Namespace: "ns-x", Path: "/a"},
		},
		{
			name: "non-ascii bytes in path",
			ref:  domain.KeyRef{Namespace: "ns", Path: "/\xff\x00"},
			want: domain.KeyRef{Namespace: "ns", Path: "/\xff\x00"},
		},
		{
			name: "empty path normalises to root",
			ref:  domain.KeyRef{Namespace: "ns", Path: ""},
			want: domain.KeyRef{Namespace: "ns", Path: "/"},
		},
		{
			name: "path without leading slash gets one",
			ref:  domain.KeyRef{Namespace: "ns", Path: "foo"},
			want: domain.KeyRef{Namespace: "ns", Path: "/foo"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			encoded := domain.EncodeKey(tc.ref)
			got, ok := domain.DecodeKey(encoded)
			require.True(t, ok, "DecodeKey failed for %q", encoded)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, encoded, domain.EncodeKey(got), "re-encoding is stable")
		})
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

func TestKeyRange_Properties(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		key           []byte
		rangeEnd      []byte
		wantSingle    bool
		wantUnbounded bool
		wantFull      bool
		wantStart     domain.KeyRef
		wantEnd       domain.KeyRef
		wantBounded   bool
		wantNamespace string
		wantConfined  bool
	}{
		{
			name:          "single key",
			key:           []byte("/ns/a"),
			wantSingle:    true,
			wantStart:     domain.KeyRef{Namespace: "ns", Path: "/a"},
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "single bare namespace key",
			key:           []byte("/ns"),
			wantSingle:    true,
			wantStart:     domain.KeyRef{Namespace: "ns", Path: "/"},
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "bounded within namespace",
			key:           []byte("/ns/a"),
			rangeEnd:      []byte("/ns/z"),
			wantStart:     domain.KeyRef{Namespace: "ns", Path: "/a"},
			wantEnd:       domain.KeyRef{Namespace: "ns", Path: "/z"},
			wantBounded:   true,
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "namespace prefix",
			key:           []byte("/ns/"),
			rangeEnd:      []byte("/ns0"),
			wantStart:     domain.KeyRef{Namespace: "ns", Path: "/"},
			wantEnd:       domain.KeyRef{Namespace: "ns", Path: "0"},
			wantBounded:   true,
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "namespace prefix starting inside",
			key:           []byte("/ns/a"),
			rangeEnd:      []byte("/ns0"),
			wantStart:     domain.KeyRef{Namespace: "ns", Path: "/a"},
			wantEnd:       domain.KeyRef{Namespace: "ns", Path: "0"},
			wantBounded:   true,
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:        "bare namespace to prefix end covers sibling namespaces",
			key:         []byte("/ns"),
			rangeEnd:    []byte("/ns0"),
			wantStart:   domain.KeyRef{Namespace: "ns", Path: "/"},
			wantEnd:     domain.KeyRef{Namespace: "ns0", Path: "/"},
			wantBounded: true,
		},
		{
			name:        "cross-namespace",
			key:         []byte("/a/x"),
			rangeEnd:    []byte("/b/y"),
			wantStart:   domain.KeyRef{Namespace: "a", Path: "/x"},
			wantEnd:     domain.KeyRef{Namespace: "b", Path: "/y"},
			wantBounded: true,
		},
		{
			name:          "from-key inside one namespace",
			key:           []byte("/m/x"),
			rangeEnd:      []byte{0},
			wantUnbounded: true,
			wantStart:     domain.KeyRef{Namespace: "m", Path: "/x"},
		},
		{
			name:          "full keyspace via slash prefix",
			key:           []byte("/"),
			rangeEnd:      []byte("0"),
			wantUnbounded: true,
			wantFull:      true,
		},
		{
			name:          "full keyspace via NUL from-key",
			key:           []byte{0},
			rangeEnd:      []byte{0},
			wantUnbounded: true,
			wantFull:      true,
		},
		{
			name:          "full keyspace via slash from-key",
			key:           []byte("/"),
			rangeEnd:      []byte{0},
			wantUnbounded: true,
			wantFull:      true,
		},
		{
			name:        "start before all keys with bounded end",
			key:         []byte{0},
			rangeEnd:    []byte("/prod0"),
			wantEnd:     domain.KeyRef{Namespace: "prod0", Path: "/"},
			wantBounded: true,
		},
		{
			name:        "slash start with bounded end inside a namespace",
			key:         []byte("/"),
			rangeEnd:    []byte("/ns/z"),
			wantEnd:     domain.KeyRef{Namespace: "ns", Path: "/z"},
			wantBounded: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kr := mustParseKeyRange(t, tc.key, tc.rangeEnd)

			assert.Equal(t, tc.wantSingle, kr.IsSingle(), "IsSingle")
			assert.Equal(t, tc.wantUnbounded, kr.IsUnbounded(), "IsUnbounded")
			assert.Equal(t, tc.wantFull, kr.IsFull(), "IsFull")
			assert.Equal(t, tc.wantStart, kr.Start(), "Start")

			end, bounded := kr.End()
			assert.Equal(t, tc.wantBounded, bounded, "End bounded")
			assert.Equal(t, tc.wantEnd, end, "End")

			ns, confined := kr.Namespace()
			assert.Equal(t, tc.wantConfined, confined, "Namespace confined")
			assert.Equal(t, tc.wantNamespace, ns, "Namespace")
		})
	}
}

// TestKeyRange_Namespace probes the ranges that Namespace confines to one
// namespace: such a range must hold no key of any other namespace, because
// authorization checks only the namespace it reports.
func TestKeyRange_Namespace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		key           []byte
		rangeEnd      []byte
		wantNamespace string
		wantConfined  bool
	}{
		{
			name:          "single key",
			key:           []byte("/ns/a"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "bounded within namespace",
			key:           []byte("/ns/a"),
			rangeEnd:      []byte("/ns/z"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "bounded up to the top path byte",
			key:           []byte("/ns/a"),
			rangeEnd:      []byte("/ns/\xff"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "bounded from namespace root",
			key:           []byte("/ns/"),
			rangeEnd:      []byte("/ns/z"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "inverted bounds inside namespace",
			key:           []byte("/ns/z"),
			rangeEnd:      []byte("/ns/a"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "bounded by bare namespace end is empty",
			key:           []byte("/ns/a"),
			rangeEnd:      []byte("/ns"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "namespace prefix",
			key:           []byte("/ns/"),
			rangeEnd:      []byte("/ns0"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "namespace prefix starting inside",
			key:           []byte("/ns/a"),
			rangeEnd:      []byte("/ns0"),
			wantNamespace: "ns",
			wantConfined:  true,
		},
		{
			name:          "short namespace prefix excludes longer sibling",
			key:           []byte("/a/"),
			rangeEnd:      []byte("/a0"),
			wantNamespace: "a",
			wantConfined:  true,
		},
		{
			name:          "long namespace prefix excludes shorter sibling",
			key:           []byte("/ab/"),
			rangeEnd:      []byte("/ab0"),
			wantNamespace: "ab",
			wantConfined:  true,
		},
		{
			name:          "dashed namespace prefix",
			key:           []byte("/ns-x/"),
			rangeEnd:      []byte("/ns-x0"),
			wantNamespace: "ns-x",
			wantConfined:  true,
		},
		{
			name:     "bare namespace to prefix end",
			key:      []byte("/ns"),
			rangeEnd: []byte("/ns0"),
		},
		{
			// Both bounds decode to "ns", but "/ns-x/…" sorts between them.
			name:     "bare namespace start bounded inside namespace",
			key:      []byte("/ns"),
			rangeEnd: []byte("/ns/z"),
		},
		{
			name:     "bare namespace start bounded by namespace root",
			key:      []byte("/ns"),
			rangeEnd: []byte("/ns/"),
		},
		{
			name:     "prefix start past the prefix end",
			key:      []byte("/ns/"),
			rangeEnd: []byte("/ns1"),
		},
		{
			name:     "end inside the zero-suffixed namespace",
			key:      []byte("/ns/"),
			rangeEnd: []byte("/ns0/x"),
		},
		{
			name:     "start in dashed sibling",
			key:      []byte("/ns-x/a"),
			rangeEnd: []byte("/ns/z"),
		},
		{
			name:     "cross-namespace",
			key:      []byte("/a/x"),
			rangeEnd: []byte("/b/y"),
		},
		{
			name:     "prefix-sibling namespaces",
			key:      []byte("/a/x"),
			rangeEnd: []byte("/ab/x"),
		},
		{
			name:     "from-key inside one namespace",
			key:      []byte("/m/x"),
			rangeEnd: []byte{0},
		},
		{
			name:     "from-key via range_end above slash",
			key:      []byte("/m/x"),
			rangeEnd: []byte("z"),
		},
		{
			name:     "full keyspace",
			key:      []byte("/"),
			rangeEnd: []byte("0"),
		},
		{
			name:     "start before all keys bounded by prefix end",
			key:      []byte{0},
			rangeEnd: []byte("/prod0"),
		},
		{
			name:     "start before all keys bounded inside a namespace",
			key:      []byte("/"),
			rangeEnd: []byte("/ns/z"),
		},
		{
			name:     "NUL start bounded inside a namespace",
			key:      []byte{0},
			rangeEnd: []byte("/ns/z"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kr := mustParseKeyRange(t, tc.key, tc.rangeEnd)

			ns, confined := kr.Namespace()
			assert.Equal(t, tc.wantConfined, confined, "confined")
			assert.Equal(t, tc.wantNamespace, ns, "namespace")

			if !confined {
				return
			}

			for _, ref := range foreignKeyRefs(ns) {
				assert.False(t, kr.Contains(ref),
					"range [%q, %q) is confined to %q but contains %+v", tc.key, tc.rangeEnd, ns, ref)
			}
		})
	}
}

// TestKeyRange_Namespace_Exhaustive builds every range from a set of
// adversarial bounds and checks that no range Namespace confines to one
// namespace contains a key of another.
func TestKeyRange_Namespace_Exhaustive(t *testing.T) {
	t.Parallel()

	starts := [][]byte{
		{0},
		[]byte("/"),
		[]byte("/ns"), []byte("/ns/"), []byte("/ns/a"), []byte("/ns/z"),
		[]byte("/a"), []byte("/a/"), []byte("/a/x"),
		[]byte("/ab"), []byte("/ab/"), []byte("/ab/x"),
	}
	ends := [][]byte{
		nil,
		{0},
		[]byte("0"),
		[]byte("/ns"), []byte("/ns/"), []byte("/ns/a"), []byte("/ns/z"), []byte("/ns/\xff"),
		[]byte("/ns0"), []byte("/ns1"), []byte("/ns-x"), []byte("/ns0/x"),
		[]byte("/a0"), []byte("/a/z"), []byte("/ab"), []byte("/ab0"), []byte("/ab/z"),
	}

	for _, start := range starts {
		for _, end := range ends {
			kr, ok := domain.ParseKeyRange(start, end)
			if !ok {
				continue
			}

			ns, confined := kr.Namespace()
			if !confined {
				continue
			}

			for _, ref := range foreignKeyRefs(ns) {
				assert.False(t, kr.Contains(ref),
					"range [%q, %q) is confined to %q but contains %+v", start, end, ns, ref)
			}
		}
	}
}

func TestKeyRange_Contains(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		key      []byte
		rangeEnd []byte
		in       []domain.KeyRef
		out      []domain.KeyRef
	}{
		{
			name: "single key matches exactly",
			key:  []byte("/ns/a"),
			in:   []domain.KeyRef{{Namespace: "ns", Path: "/a"}},
			out: []domain.KeyRef{
				{Namespace: "ns", Path: "/a/"},
				{Namespace: "ns", Path: "/a/b"},
				{Namespace: "ns", Path: "/ab"},
				{Namespace: "ns", Path: "/"},
				{Namespace: "ns-x", Path: "/a"},
			},
		},
		{
			name: "single bare namespace key is the namespace root",
			key:  []byte("/ns"),
			in:   []domain.KeyRef{{Namespace: "ns", Path: "/"}},
			out: []domain.KeyRef{
				{Namespace: "ns", Path: "/a"},
				{Namespace: "ns-x", Path: "/"},
			},
		},
		{
			name: "single root key with trailing slash",
			key:  []byte("/ns/"),
			in:   []domain.KeyRef{{Namespace: "ns", Path: "/"}},
			out:  []domain.KeyRef{{Namespace: "ns", Path: "/a"}},
		},
		{
			name:     "bounded is lower-inclusive upper-exclusive",
			key:      []byte("/ns/b"),
			rangeEnd: []byte("/ns/d"),
			in: []domain.KeyRef{
				{Namespace: "ns", Path: "/b"},
				{Namespace: "ns", Path: "/b/x"},
				{Namespace: "ns", Path: "/c"},
				{Namespace: "ns", Path: "/czzz"},
			},
			out: []domain.KeyRef{
				{Namespace: "ns", Path: "/a"},
				{Namespace: "ns", Path: "/"},
				{Namespace: "ns", Path: "/d"},
				{Namespace: "ns", Path: "/d/x"},
				{Namespace: "ns", Path: "/e"},
			},
		},
		{
			name:     "byte order not path order",
			key:      []byte("/ns/a"),
			rangeEnd: []byte("/ns/a0"),
			in: []domain.KeyRef{
				{Namespace: "ns", Path: "/a"},
				{Namespace: "ns", Path: "/a-x"},
				{Namespace: "ns", Path: "/a.x"},
				{Namespace: "ns", Path: "/a/x"},
			},
			out: []domain.KeyRef{
				{Namespace: "ns", Path: "/a0"},
				{Namespace: "ns", Path: "/aa"},
			},
		},
		{
			name:     "namespace prefix",
			key:      []byte("/ns/"),
			rangeEnd: []byte("/ns0"),
			in: []domain.KeyRef{
				{Namespace: "ns", Path: "/"},
				{Namespace: "ns", Path: "/a"},
				{Namespace: "ns", Path: "/\xff"},
			},
			out: []domain.KeyRef{
				{Namespace: "ns-x", Path: "/a"},
				{Namespace: "ns0", Path: "/"},
				{Namespace: "nsa", Path: "/"},
				{Namespace: "n", Path: "/"},
			},
		},
		{
			name:     "bare namespace to prefix end holds dashed sibling",
			key:      []byte("/ns"),
			rangeEnd: []byte("/ns0"),
			in: []domain.KeyRef{
				{Namespace: "ns", Path: "/a"},
				{Namespace: "ns-x", Path: "/a"},
				{Namespace: "ns.x", Path: "/a"},
			},
			out: []domain.KeyRef{
				{Namespace: "ns0", Path: "/"},
				{Namespace: "nsa", Path: "/"},
			},
		},
		{
			name:     "cross-namespace holds namespaces between bounds",
			key:      []byte("/a/x"),
			rangeEnd: []byte("/c/y"),
			in: []domain.KeyRef{
				{Namespace: "a", Path: "/x"},
				{Namespace: "ab", Path: "/"},
				{Namespace: "b", Path: "/anything"},
				{Namespace: "c", Path: "/x"},
			},
			out: []domain.KeyRef{
				{Namespace: "a", Path: "/w"},
				{Namespace: "c", Path: "/y"},
				{Namespace: "d", Path: "/"},
			},
		},
		{
			name:     "from-key excludes keys below start",
			key:      []byte("/m/x"),
			rangeEnd: []byte{0},
			in: []domain.KeyRef{
				{Namespace: "m", Path: "/x"},
				{Namespace: "m", Path: "/y"},
				{Namespace: "n", Path: "/"},
				{Namespace: "zzz", Path: "/\xff"},
			},
			out: []domain.KeyRef{
				{Namespace: "m", Path: "/w"},
				{Namespace: "m", Path: "/"},
				{Namespace: "a", Path: "/x"},
			},
		},
		{
			name:     "full keyspace holds everything",
			key:      []byte("/"),
			rangeEnd: []byte("0"),
			in: []domain.KeyRef{
				{Namespace: "a", Path: "/"},
				{Namespace: "0", Path: "/"},
				{Namespace: "ns", Path: "/x"},
				{Namespace: "zzz", Path: "/\xff"},
			},
		},
		{
			name:     "start before all keys bounded by prefix end",
			key:      []byte{0},
			rangeEnd: []byte("/prod0"),
			in: []domain.KeyRef{
				{Namespace: "a", Path: "/x"},
				{Namespace: "prod", Path: "/x"},
				{Namespace: "prod-x", Path: "/y"},
			},
			out: []domain.KeyRef{
				{Namespace: "prod0", Path: "/"},
				{Namespace: "prodx", Path: "/"},
				{Namespace: "z", Path: "/"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kr := mustParseKeyRange(t, tc.key, tc.rangeEnd)

			for _, ref := range tc.in {
				assert.True(t, kr.Contains(ref), "want %+v in range", ref)
			}

			for _, ref := range tc.out {
				assert.False(t, kr.Contains(ref), "want %+v out of range", ref)
			}
		})
	}
}

func TestKeyRange_Constructors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		got      domain.KeyRange
		key      []byte
		rangeEnd []byte
	}{
		{
			name: "SingleKeyRange",
			got:  domain.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/a"}),
			key:  domain.EncodeKey(domain.KeyRef{Namespace: "ns", Path: "/a"}),
		},
		{
			name: "KeyRangeBetween",
			got: domain.KeyRangeBetween(
				domain.KeyRef{Namespace: "ns", Path: "/a"},
				domain.KeyRef{Namespace: "ns", Path: "/z"},
			),
			key:      domain.EncodeKey(domain.KeyRef{Namespace: "ns", Path: "/a"}),
			rangeEnd: domain.EncodeKey(domain.KeyRef{Namespace: "ns", Path: "/z"}),
		},
		{
			name: "KeyRangeBetween across namespaces",
			got: domain.KeyRangeBetween(
				domain.KeyRef{Namespace: "a", Path: "/x"},
				domain.KeyRef{Namespace: "b", Path: "/y"},
			),
			key:      domain.EncodeKey(domain.KeyRef{Namespace: "a", Path: "/x"}),
			rangeEnd: domain.EncodeKey(domain.KeyRef{Namespace: "b", Path: "/y"}),
		},
		{
			name:     "KeyRangeFrom",
			got:      domain.KeyRangeFrom(domain.KeyRef{Namespace: "m", Path: "/x"}),
			key:      domain.EncodeKey(domain.KeyRef{Namespace: "m", Path: "/x"}),
			rangeEnd: []byte{0},
		},
		{
			name:     "NamespaceKeyRange",
			got:      domain.NamespaceKeyRange("ns"),
			key:      domain.EncodeKey(domain.KeyRef{Namespace: "ns", Path: "/"}),
			rangeEnd: []byte("/ns0"),
		},
		{
			name:     "FullKeyRange as NUL from-key",
			got:      domain.FullKeyRange(),
			key:      []byte{0},
			rangeEnd: []byte{0},
		},
		{
			name:     "FullKeyRange as slash prefix",
			got:      domain.FullKeyRange(),
			key:      []byte("/"),
			rangeEnd: []byte("0"),
		},
		{
			name:     "FullKeyRange as slash from-key",
			got:      domain.FullKeyRange(),
			key:      []byte("/"),
			rangeEnd: []byte{0},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := mustParseKeyRange(t, tc.key, tc.rangeEnd)

			assert.Equal(t, want.IsSingle(), tc.got.IsSingle(), "IsSingle")
			assert.Equal(t, want.IsUnbounded(), tc.got.IsUnbounded(), "IsUnbounded")
			assert.Equal(t, want.IsFull(), tc.got.IsFull(), "IsFull")
			assert.Equal(t, want.Start(), tc.got.Start(), "Start")

			wantEnd, wantBounded := want.End()
			gotEnd, gotBounded := tc.got.End()
			assert.Equal(t, wantBounded, gotBounded, "End bounded")
			assert.Equal(t, wantEnd, gotEnd, "End")

			wantNS, wantConfined := want.Namespace()
			gotNS, gotConfined := tc.got.Namespace()
			assert.Equal(t, wantConfined, gotConfined, "Namespace confined")
			assert.Equal(t, wantNS, gotNS, "Namespace")

			for _, ref := range probeKeyRefs() {
				assert.Equal(t, want.Contains(ref), tc.got.Contains(ref), "Contains(%+v)", ref)
			}
		})
	}
}

func mustParseKeyRange(t *testing.T, key, rangeEnd []byte) domain.KeyRange {
	t.Helper()

	kr, ok := domain.ParseKeyRange(key, rangeEnd)
	require.True(t, ok, "ParseKeyRange(%q, %q) rejected", key, rangeEnd)

	return kr
}

// foreignKeyRefs returns keys of namespaces other than ns that sort close to
// it in etcd byte order: suffixes below and above '/', the prefix-end
// namespace, a prefix of ns and namespaces ns is a prefix of.
func foreignKeyRefs(ns string) []domain.KeyRef {
	namespaces := []string{
		ns + "-x", ns + ".x", ns + "-", ns + "!", ns + "0", ns + "1", ns + "a", ns + "z",
		"a" + ns, "0" + ns, "z" + ns,
	}
	if len(ns) > 1 {
		namespaces = append(namespaces, ns[:len(ns)-1])
	}

	paths := []string{"/", "/a", "/z", "/0", "/-", "/\xff"}

	refs := make([]domain.KeyRef, 0, len(namespaces)*len(paths))
	for _, other := range namespaces {
		for _, path := range paths {
			refs = append(refs, domain.KeyRef{Namespace: other, Path: path})
		}
	}

	return refs
}

func probeKeyRefs() []domain.KeyRef {
	namespaces := []string{"a", "b", "m", "n", "ns", "ns-x", "ns0", "nsa", "z"}
	paths := []string{"/", "/a", "/w", "/x", "/y", "/z", "/\xff"}

	refs := make([]domain.KeyRef, 0, len(namespaces)*len(paths))
	for _, ns := range namespaces {
		for _, path := range paths {
			refs = append(refs, domain.KeyRef{Namespace: ns, Path: path})
		}
	}

	return refs
}
