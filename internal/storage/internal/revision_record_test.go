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

			data, err := internal.MarshalRevisionRecord(tt.in)
			require.NoError(t, err)

			var got domain.RevisionRecord
			require.NoError(t, internal.UnmarshalRevisionRecord(data, &got))
			assert.Equal(t, tt.want, got, "key and rev are not encoded")
		})
	}
}

func TestMarshalRevisionRecord_ValueSize(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("allocates a value of about 2 GiB (lazily committed)")
	}

	tests := []struct {
		name    string
		rec     func() domain.RevisionRecord
		errIs   error
		wantErr string
	}{
		{
			name: "value one byte over the limit is refused",
			rec: func() domain.RevisionRecord {
				return domain.RevisionRecord{Value: make([]byte, internal.MaxRevisionRecordValueSize+1)}
			},
			errIs:   internal.ErrRevisionRecordTooLarge,
			wantErr: "marshal revision record: 2147483605 bytes: revision record value too large",
		},
		{
			name: "oversized value on a tombstone is dropped, not refused",
			rec: func() domain.RevisionRecord {
				return domain.RevisionRecord{
					Deleted: true,
					Value:   make([]byte, internal.MaxRevisionRecordValueSize+1),
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data, err := internal.MarshalRevisionRecord(tt.rec())

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.EqualError(t, err, tt.wantErr)
				assert.Nil(t, data)

				return
			}

			require.NoError(t, err)

			var got domain.RevisionRecord
			require.NoError(t, internal.UnmarshalRevisionRecord(data, &got))
			assert.Equal(t, domain.RevisionRecord{Deleted: true}, got)
		})
	}
}

func TestUnmarshalRevisionRecord(t *testing.T) {
	t.Parallel()

	valid, err := internal.MarshalRevisionRecord(domain.RevisionRecord{Value: []byte("v"), Version: 1})
	require.NoError(t, err)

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

func TestUnmarshalRevisionRecordMeta(t *testing.T) {
	t.Parallel()

	marshal := func(t *testing.T, rec domain.RevisionRecord) []byte {
		t.Helper()

		data, err := internal.MarshalRevisionRecord(rec)
		require.NoError(t, err)

		return data
	}

	tests := []struct {
		name    string
		data    func(t *testing.T) []byte
		start   domain.RevisionRecord
		errIs   error
		wantErr string
		want    domain.RevisionRecord
	}{
		{
			name: "live record: metadata filled, value left nil",
			data: func(t *testing.T) []byte {
				t.Helper()

				return marshal(t, domain.RevisionRecord{
					Value:     []byte("value"),
					Version:   3,
					CreateRev: 4,
					Lease:     7,
					PrevRev:   domain.Revision{Main: 9, Sub: 1},
				})
			},
			start: domain.RevisionRecord{
				Key:   domain.KeyRef{Namespace: "ns", Path: "/a"},
				Rev:   domain.Revision{Main: 10, Sub: 2},
				Value: []byte("stale"),
			},
			want: domain.RevisionRecord{
				Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
				Rev:       domain.Revision{Main: 10, Sub: 2},
				Version:   3,
				CreateRev: 4,
				Lease:     7,
				PrevRev:   domain.Revision{Main: 9, Sub: 1},
			},
		},
		{
			name: "tombstone: deleted flag read",
			data: func(t *testing.T) []byte {
				t.Helper()

				return marshal(t, domain.RevisionRecord{Deleted: true, PrevRev: domain.Revision{Main: 3}})
			},
			want: domain.RevisionRecord{Deleted: true, PrevRev: domain.Revision{Main: 3}},
		},
		{
			name: "empty data",
			data: func(*testing.T) []byte {
				return nil
			},
			errIs:   internal.ErrRevisionRecordTruncated,
			wantErr: "unmarshal revision record: revision record truncated",
		},
		{
			name: "truncated header",
			data: func(t *testing.T) []byte {
				t.Helper()

				return marshal(t, domain.RevisionRecord{Value: []byte("v")})[:41]
			},
			errIs:   internal.ErrRevisionRecordTruncated,
			wantErr: "unmarshal revision record: revision record truncated",
		},
		{
			name: "unknown format",
			data: func(t *testing.T) []byte {
				t.Helper()

				data := marshal(t, domain.RevisionRecord{Value: []byte("v")})
				data[0] = 2

				return data
			},
			errIs:   internal.ErrRevisionRecordUnknownFormat,
			wantErr: "unmarshal revision record: format 2: revision record format unknown",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := tt.start
			err := internal.UnmarshalRevisionRecordMeta(tt.data(t), &rec)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, rec)
		})
	}
}

func TestUnmarshalRevisionRecord_CopiesValue(t *testing.T) {
	t.Parallel()

	data, err := internal.MarshalRevisionRecord(domain.RevisionRecord{Value: []byte("abc")})
	require.NoError(t, err)

	var rec domain.RevisionRecord
	require.NoError(t, internal.UnmarshalRevisionRecord(data, &rec))

	for i := range data {
		data[i] = 'x'
	}

	assert.Equal(t, []byte("abc"), rec.Value, "the decoded value does not alias the input")
}
