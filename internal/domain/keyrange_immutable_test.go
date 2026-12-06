package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// The caller's buffers — a gRPC request's key bytes — may be reused after a
// range is built; the range must not change with them.
func TestNewKeyRange_CopiesItsBounds(t *testing.T) {
	t.Parallel()

	start := []byte("/ns/a")
	end := []byte("/ns/m")

	kr, err := domain.NewKeyRange(start, end)
	require.NoError(t, err)

	copy(start, "/zz/a")
	copy(end, "/zz/m")

	ns, confined := kr.Namespace()
	assert.True(t, confined)
	assert.Equal(t, "ns", ns)
	assert.True(t, kr.Contains(domain.KeyRef{Namespace: "ns", Path: "/b"}))
	assert.False(t, kr.Contains(domain.KeyRef{Namespace: "zz", Path: "/b"}))
	assert.Equal(t, domain.KeyRef{Namespace: "ns", Path: "/a"}, kr.Start())

	gotEnd, _ := kr.End()
	assert.Equal(t, domain.KeyRef{Namespace: "ns", Path: "/m"}, gotEnd)
}
