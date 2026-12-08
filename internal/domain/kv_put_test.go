package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestKVPairAfterPut(t *testing.T) {
	t.Parallel()

	ref := domain.KeyRef{Namespace: "prod", Path: "/svc/leader"}

	tests := []struct {
		name  string
		prev  *domain.KVPair
		value []byte
		lease int64
		rev   int64
		want  *domain.KVPair
	}{
		{
			name:  "new key starts at version 1 created at rev",
			value: []byte("a"),
			lease: 7,
			rev:   10,
			want: &domain.KVPair{
				Namespace: "prod", Path: "/svc/leader", Value: []byte("a"),
				CreateRevision: 10, ModRevision: 10, Version: 1, Lease: 7,
			},
		},
		{
			name: "existing key keeps create revision and bumps version",
			prev: &domain.KVPair{
				Namespace: "prod", Path: "/svc/leader", Value: []byte("old"),
				CreateRevision: 3, ModRevision: 8, Version: 4, Lease: 7,
			},
			value: []byte("b"),
			lease: 9,
			rev:   12,
			want: &domain.KVPair{
				Namespace: "prod", Path: "/svc/leader", Value: []byte("b"),
				CreateRevision: 3, ModRevision: 12, Version: 5, Lease: 9,
			},
		},
		{
			name: "lease is taken as resolved, not from prev",
			prev: &domain.KVPair{
				Namespace: "prod", Path: "/svc/leader",
				CreateRevision: 3, ModRevision: 8, Version: 1, Lease: 7,
			},
			value: []byte("c"),
			rev:   13,
			want: &domain.KVPair{
				Namespace: "prod", Path: "/svc/leader", Value: []byte("c"),
				CreateRevision: 3, ModRevision: 13, Version: 2,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := domain.KVPairAfterPut(tt.prev, ref, tt.value, tt.lease, tt.rev)

			assert.Equal(t, tt.want, got)
		})
	}
}
