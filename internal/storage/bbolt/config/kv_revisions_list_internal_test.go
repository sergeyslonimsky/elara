package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// TestRepository_ListRevisionRecords_LegacyChanges lists a store migrated from
// the pre-record format (see newPreRecordRepo): a change without a record is
// rebuilt from its changelog entry — a delete as a tombstone, a put with the
// value of the legacy history row, the changelog's version and no create
// revision — and a change the migration seeded comes from its record.
func TestRepository_ListRevisionRecords_LegacyChanges(t *testing.T) {
	t.Parallel()

	repo := newPreRecordRepo(t)

	_, err := repo.MigrateRevisionRecords(t.Context())
	require.NoError(t, err)

	ref := func(path string) domain.KeyRef { return domain.KeyRef{Namespace: "ns", Path: path} }

	all := []*domain.RevisionRecord{
		{Key: ref("/gone"), Rev: domain.Revision{Main: 1}, Value: []byte("g1"), Version: 1},
		{Key: ref("/a"), Rev: domain.Revision{Main: 2}, Value: []byte("a2"), Version: 2},
		{Key: ref("/b"), Rev: domain.Revision{Main: 3}, Value: []byte("b3"), Version: 1, CreateRev: 3},
		{Key: ref("/a"), Rev: domain.Revision{Main: 4}, Value: []byte("a4"), Version: 4},
		{Key: ref("/gone"), Rev: domain.Revision{Main: 5}, Deleted: true},
		{Key: ref("/a"), Rev: domain.Revision{Main: 6}, Value: []byte("a6"), Version: 3, CreateRev: 2, Lease: 9},
	}

	tests := []struct {
		name  string
		since int64
		want  []*domain.RevisionRecord
	}{
		{name: "from the start", since: 0, want: all},
		{name: "the delete and the seeded record", since: 4, want: all[4:]},
		{name: "at the compacted revision", since: 5, want: all[5:]},
		{name: "after the current revision", since: 6, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			page, err := repo.ListRevisionRecords(t.Context(), tt.since, 100)
			require.NoError(t, err)
			assert.Equal(t, domain.RevisionPage{
				Bounds:  domain.RevisionBounds{Current: 6, Compacted: 6},
				Records: tt.want,
			}, page)
		})
	}
}
