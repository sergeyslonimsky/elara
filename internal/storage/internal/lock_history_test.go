package internal_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestChangelogEntry_Key(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		entry            func() internal.ChangelogEntry
		wantRawPath      []byte
		wantRawNamespace []byte
		want             domain.KeyRef
	}{
		{
			name: "valid UTF-8 key keeps no raw bytes",
			entry: func() internal.ChangelogEntry {
				var e internal.ChangelogEntry
				e.SetKey(domain.KeyRef{Namespace: "ns", Path: "/a/�"})

				return e
			},
			want: domain.KeyRef{Namespace: "ns", Path: "/a/�"},
		},
		{
			name: "invalid UTF-8 path keeps its exact bytes",
			entry: func() internal.ChangelogEntry {
				var e internal.ChangelogEntry
				e.SetKey(domain.KeyRef{Namespace: "ns", Path: "/\xff"})

				return e
			},
			wantRawPath: []byte("/\xff"),
			want:        domain.KeyRef{Namespace: "ns", Path: "/\xff"},
		},
		{
			name: "invalid UTF-8 namespace keeps its exact bytes",
			entry: func() internal.ChangelogEntry {
				var e internal.ChangelogEntry
				e.SetKey(domain.KeyRef{Namespace: "n\xfe", Path: "/a"})

				return e
			},
			wantRawNamespace: []byte("n\xfe"),
			want:             domain.KeyRef{Namespace: "n\xfe", Path: "/a"},
		},
		{
			name: "SetKey with a valid key clears raw bytes left from a previous key",
			entry: func() internal.ChangelogEntry {
				var e internal.ChangelogEntry
				e.SetKey(domain.KeyRef{Namespace: "n\xfe", Path: "/\xff"})
				e.SetKey(domain.KeyRef{Namespace: "ns", Path: "/b"})

				return e
			},
			want: domain.KeyRef{Namespace: "ns", Path: "/b"},
		},
		{
			name: "legacy entry without raw fields returns its strings",
			entry: func() internal.ChangelogEntry {
				return internal.ChangelogEntry{Namespace: "ns", Path: "/�"}
			},
			want: domain.KeyRef{Namespace: "ns", Path: "/�"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			entry := tt.entry()
			assert.Equal(t, tt.wantRawPath, entry.RawPath)
			assert.Equal(t, tt.wantRawNamespace, entry.RawNamespace)

			codec := bbolt.JSONCodec[internal.ChangelogEntry]{}
			data, err := codec.Marshal(entry)
			require.NoError(t, err)

			var decoded internal.ChangelogEntry
			require.NoError(t, codec.Unmarshal(data, &decoded))

			assert.Equal(t, tt.want, decoded.Key(), "key survives a JSON round trip byte for byte")
		})
	}
}
