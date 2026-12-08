package v2_test

import (
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	v2 "github.com/sergeyslonimsky/elara/internal/handler/v2"
	commonv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/common/v1"
)

func TestPageParams(t *testing.T) {
	t.Parallel()

	sort := domain.SortParams{Field: "name", Desc: true}

	tests := []struct {
		name    string
		req     *commonv1.PaginationRequest
		want    domain.PageParams
		wantErr string
	}{
		{
			name: "nil request yields a zero window with sort",
			req:  nil,
			want: domain.PageParams{Sort: sort},
		},
		{
			name: "valid window is copied",
			req:  &commonv1.PaginationRequest{Limit: 10, Offset: 30},
			want: domain.PageParams{Limit: 10, Offset: 30, Sort: sort},
		},
		{
			name:    "negative limit is rejected",
			req:     &commonv1.PaginationRequest{Limit: -1},
			wantErr: "normalize limit:",
		},
		{
			name:    "limit above maximum is rejected",
			req:     &commonv1.PaginationRequest{Limit: 10_001},
			wantErr: "normalize limit:",
		},
		{
			name:    "negative offset is rejected",
			req:     &commonv1.PaginationRequest{Limit: 10, Offset: -1},
			wantErr: "normalize offset:",
		},
		{
			name:    "offset above maximum is rejected",
			req:     &commonv1.PaginationRequest{Offset: 1_000_001},
			wantErr: "normalize offset:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := v2.PageParams(tt.req, sort)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPageResponse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		page domain.Page[string]
		want *commonv1.PaginationResponse
	}{
		{
			name: "copies total, limit and offset",
			page: domain.Page[string]{Items: []string{"a", "b"}, Total: 12, Limit: 2, Offset: 4},
			want: &commonv1.PaginationResponse{Total: 12, Limit: 2, Offset: 4},
		},
		{
			name: "empty page",
			page: domain.EmptyPage[string](domain.PageParams{Limit: 20}),
			want: &commonv1.PaginationResponse{Limit: 20},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := v2.PageResponse(tt.page)

			assert.Equal(t, tt.want.GetTotal(), got.GetTotal())
			assert.Equal(t, tt.want.GetLimit(), got.GetLimit())
			assert.Equal(t, tt.want.GetOffset(), got.GetOffset())
		})
	}
}
