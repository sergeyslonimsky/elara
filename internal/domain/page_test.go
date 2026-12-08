package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestPageParams_WithDefaults(t *testing.T) {
	t.Parallel()

	sort := domain.SortParams{Field: "name", Desc: true}

	tests := []struct {
		name   string
		params domain.PageParams
		want   domain.PageParams
	}{
		{
			name:   "zero limit gets the default",
			params: domain.PageParams{Offset: 5, Sort: sort},
			want:   domain.PageParams{Limit: domain.DefaultPageLimit, Offset: 5, Sort: sort},
		},
		{
			name:   "negative limit gets the default",
			params: domain.PageParams{Limit: -1},
			want:   domain.PageParams{Limit: domain.DefaultPageLimit},
		},
		{
			name:   "positive limit is kept",
			params: domain.PageParams{Limit: 7, Offset: 3, Sort: sort},
			want:   domain.PageParams{Limit: 7, Offset: 3, Sort: sort},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.params.WithDefaults())
		})
	}
}

func TestEmptyPage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params domain.PageParams
		want   domain.Page[string]
	}{
		{
			name:   "echoes limit and offset with non-nil items",
			params: domain.PageParams{Limit: 10, Offset: 30},
			want:   domain.Page[string]{Items: []string{}, Limit: 10, Offset: 30},
		},
		{
			name:   "zero params",
			params: domain.PageParams{},
			want:   domain.Page[string]{Items: []string{}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := domain.EmptyPage[string](tt.params)

			assert.Equal(t, tt.want, got)
			assert.NotNil(t, got.Items)
		})
	}
}
