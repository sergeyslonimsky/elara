package internal_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
)

func TestMarshalRevisionRecord_RoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   domain.RevisionRecord
		want domain.RevisionRecord
	}{
		{
			name: "live record with value, lease and prev rev",
			in: domain.RevisionRecord{
				Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
				Rev:       domain.Revision{Main: 10, Sub: 2},
				Value:     []byte("value"),
				Version:   3,
				CreateRev: 4,
				Lease:     7,
				PrevRev:   domain.Revision{Main: 9, Sub: 1},
			},
			want: domain.RevisionRecord{
				Value:     []byte("value"),
				Version:   3,
				CreateRev: 4,
				Lease:     7,
				PrevRev:   domain.Revision{Main: 9, Sub: 1},
			},
		},
		{
			name: "live record with empty value",
			in:   domain.RevisionRecord{Version: 1, CreateRev: 5},
			want: domain.RevisionRecord{Value: []byte{}, Version: 1, CreateRev: 5},
		},
		{
			name: "tombstone drops its value",
			in: domain.RevisionRecord{
				Deleted: true,
				Value:   []byte("ignored"),
				PrevRev: domain.Revision{Main: 3},
			},
			want: domain.RevisionRecord{Deleted: true, PrevRev: domain.Revision{Main: 3}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got domain.RevisionRecord
			require.NoError(t, internal.UnmarshalRevisionRecord(internal.MarshalRevisionRecord(tt.in), &got))
			assert.Equal(t, tt.want, got, "key and rev are not encoded")
		})
	}
}

func TestUnmarshalRevisionRecord(t *testing.T) {
	t.Parallel()

	valid := internal.MarshalRevisionRecord(domain.RevisionRecord{Value: []byte("v"), Version: 1})

	tests := []struct {
		name    string
		data    []byte
		errIs   error
		wantErr string
	}{
		{
			name:    "empty data",
			data:    nil,
			errIs:   internal.ErrRevisionRecordTruncated,
			wantErr: "unmarshal revision record: revision record truncated",
		},
		{
			name:    "unknown format",
			data:    append([]byte{2}, valid[1:]...),
			errIs:   internal.ErrRevisionRecordUnknownFormat,
			wantErr: "unmarshal revision record: format 2: revision record format unknown",
		},
		{
			name:    "header shorter than 42 bytes",
			data:    valid[:41],
			errIs:   internal.ErrRevisionRecordTruncated,
			wantErr: "unmarshal revision record: revision record truncated",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var rec domain.RevisionRecord
			err := internal.UnmarshalRevisionRecord(tt.data, &rec)

			require.ErrorIs(t, err, tt.errIs)
			require.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestUnmarshalRevisionRecord_CopiesValue(t *testing.T) {
	t.Parallel()

	data := internal.MarshalRevisionRecord(domain.RevisionRecord{Value: []byte("abc")})

	var rec domain.RevisionRecord
	require.NoError(t, internal.UnmarshalRevisionRecord(data, &rec))

	for i := range data {
		data[i] = 'x'
	}

	assert.Equal(t, []byte("abc"), rec.Value, "the decoded value does not alias the input")
}
