package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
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

			page, err := repo.ListRevisionRecords(t.Context(), tt.since, 100, false)
			require.NoError(t, err)
			assert.Equal(t, domain.RevisionPage{
				Bounds:  domain.RevisionBounds{Current: 6, Compacted: 6},
				Records: tt.want,
			}, page)
		})
	}
}

// TestRepository_ListRevisionRecords_WithPrevAfterMigration resolves previous
// states on a migrated store: nothing at or below the compacted revision, and
// the seeded record for the first change of a key after it.
func TestRepository_ListRevisionRecords_WithPrevAfterMigration(t *testing.T) {
	t.Parallel()

	repo := newPreRecordRepo(t)
	ctx := t.Context()

	_, err := repo.MigrateRevisionRecords(ctx)
	require.NoError(t, err)

	_, r7, err := repo.PutKey(ctx, "ns", "/a", []byte("a7"), domain.LeaseAssignment{})
	require.NoError(t, err)
	_, r8, err := repo.DeleteRangeKeys(
		ctx,
		domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/b"}),
		false,
	)
	require.NoError(t, err)

	page, err := repo.ListRevisionRecords(ctx, 0, 100, true)
	require.NoError(t, err)
	require.Len(t, page.Records, 8, "six legacy changes and two new ones")

	assert.Equal(t, map[domain.Revision]*domain.RevisionRecord{
		{Main: r7}: {
			Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
			Rev:       domain.Revision{Main: 6},
			Value:     []byte("a6"),
			Version:   3,
			CreateRev: 2,
			Lease:     9,
		},
		{Main: r8}: {
			Key:       domain.KeyRef{Namespace: "ns", Path: "/b"},
			Rev:       domain.Revision{Main: 3},
			Value:     []byte("b3"),
			Version:   1,
			CreateRev: 3,
		},
	}, page.Prev)
}
