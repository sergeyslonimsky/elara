package config

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	storagebbolt "github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

func TestParseChangelogKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		key  []byte
		want domain.Revision
	}{
		{
			name: "legacy 8-byte key reads as sub 0",
			key:  revisionBytes(42),
			want: domain.Revision{Main: 42, Sub: 0},
		},
		{
			name: "16-byte key carries main and sub",
			key:  changelogKey(domain.Revision{Main: 7, Sub: 3}),
			want: domain.Revision{Main: 7, Sub: 3},
		},
		{
			name: "16-byte key with sub 0",
			key:  changelogKey(domain.Revision{Main: 9}),
			want: domain.Revision{Main: 9, Sub: 0},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, parseChangelogKey(tt.key))
		})
	}
}

func TestChangelogKey_Layout(t *testing.T) {
	t.Parallel()

	key := changelogKey(domain.Revision{Main: 1, Sub: 2})
	require.Len(t, key, changelogKeySize)
	assert.Equal(t, revisionBytes(1), key[:revisionSize], "main comes first")
	assert.Equal(t, revisionBytes(2), key[revisionSize:], "sub follows")

	// A legacy key sorts before any new key of the same main, and both sort
	// before the next main, so a cursor still walks commit order.
	assert.Less(t, string(revisionBytes(1)), string(changelogKey(domain.Revision{Main: 1})))
	assert.Less(t, string(changelogKey(domain.Revision{Main: 1, Sub: 99})), string(revisionBytes(2)))
}

// newLegacyRepo opens a store holding two changes written in the pre-sub-revision
// layout: config /old at revision 1 (created) and revision 2 (updated), each
// recorded under an 8-byte changelog key.
func newLegacyRepo(t *testing.T) *Repository {
	t.Helper()

	store, err := storagebbolt.Open(filepath.Join(t.TempDir(), "legacy.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	mgr := bbolt.NewManager(store.DB())

	err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
		q := mgr.GetQuerier(ctx)

		for rev, change := range map[int64]struct {
			typ     domain.EventType
			content string
		}{
			1: {domain.EventTypeCreated, "v1"},
			2: {domain.EventTypeUpdated, "v2"},
		} {
			if err := q.Bucket(bucketHistory).Put(historyKey("ns", "/old", rev), []byte(change.content)); err != nil {
				return err
			}

			entry := internal.ChangelogEntry{
				Type:      int(change.typ),
				Path:      "/old",
				Namespace: "ns",
				Version:   rev,
				Timestamp: time.Now(),
			}
			if err := bbolt.Put(q, bucketChangelog, revisionBytes(rev), entry); err != nil {
				return err
			}
		}

		return q.Bucket(bucketSys).Put([]byte(sysRevisionKeyName), revisionBytes(2))
	})
	require.NoError(t, err)

	return NewRepository(mgr)
}

func TestRepository_ListChanges_ReadsLegacyChangelogKeys(t *testing.T) {
	t.Parallel()

	repo := newLegacyRepo(t)
	ctx := t.Context()

	// A change written with the current layout lands after the legacy ones.
	_, rev, err := repo.PutKey(ctx, "ns", "/new", []byte("v"), domain.LeaseAssignment{})
	require.NoError(t, err)
	require.Equal(t, int64(3), rev, "the stored revision continues from the legacy counter")

	changes, err := repo.ListChanges(ctx, 0, 100)
	require.NoError(t, err)

	type summary struct {
		Revision int64
		Type     domain.EventType
		Path     string
	}

	got := make([]summary, 0, len(changes))
	for _, c := range changes {
		got = append(got, summary{c.Revision, c.Type, c.Path})
	}

	assert.Equal(t, []summary{
		{1, domain.EventTypeCreated, "/old"},
		{2, domain.EventTypeUpdated, "/old"},
		{3, domain.EventTypeCreated, "/new"},
	}, got)

	tail, err := repo.ListChanges(ctx, 1, 100)
	require.NoError(t, err)
	require.Len(t, tail, 2, "since skips a legacy revision")
	assert.Equal(t, int64(2), tail[0].Revision)
}

func TestRepository_GetAtRevision_ReadsLegacyChangelogKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		revision    int64
		wantContent string
		wantType    domain.EventType
	}{
		{name: "legacy create", revision: 1, wantContent: "v1", wantType: domain.EventTypeCreated},
		{name: "legacy update", revision: 2, wantContent: "v2", wantType: domain.EventTypeUpdated},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := newLegacyRepo(t)

			entry, err := repo.GetAtRevision(t.Context(), "/old", "ns", tt.revision)
			require.NoError(t, err)
			assert.Equal(t, tt.revision, entry.Revision)
			assert.Equal(t, tt.wantContent, entry.Content)
			assert.Equal(t, tt.wantType, entry.EventType, "the event type comes from the legacy changelog entry")
			assert.False(t, entry.Timestamp.IsZero(), "the timestamp comes from the legacy changelog entry")
		})
	}
}
