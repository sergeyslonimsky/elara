package sliceutil_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/util/sliceutil"
)

func TestMap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   []int
		want []string
	}{
		{name: "maps every element in order", in: []int{3, 1, 2}, want: []string{"3", "1", "2"}},
		{name: "empty input gives empty non-nil output", in: []int{}, want: []string{}},
		{name: "nil input gives empty non-nil output", in: nil, want: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, sliceutil.Map(tt.in, strconv.Itoa))
		})
	}
}
