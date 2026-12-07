package config_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	configrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/config"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// prunePaths are the keys of the prune scenario.
var prunePaths = []string{"/hot", "/cold", "/late", "/gone"}

// pruneRevs are the revisions the prune scenario committed.
type pruneRevs struct {
	hot1, cold, late, hot2, gone, goneDel, hot3, lateDel, hot4, hot5 int64
}

// upTo is the boundary the scenario prunes to: its third /hot write.
func (r pruneRevs) upTo() int64 { return r.hot3 }

// kept is every revision whose change survives pruning to upTo: the newest
// change below upTo of each live key, every change at upTo together with the
// change it superseded (a watch may start at the compacted revision), and
// everything above upTo.
func (r pruneRevs) kept() []int64 {
	return []int64{r.cold, r.late, r.hot2, r.hot3, r.lateDel, r.hot4, r.hot5}
}

// pruneView is everything pruning may change, or must leave as it was.
type pruneView struct {
	Records map[string][]*domain.RevisionRecord
	// Changes is the changelog as ListRevisionRecords walks it from the
	// start: one record per changelog entry left.
	Changes   []*domain.RevisionRecord
	Histories map[string][]*domain.HistoryEntry
	// Range holds the namespace read at each revision from upTo to current;
	// key 0 is the current read.
	Range map[int64][]*domain.KVPair
	// PageRecords and PagePrev are the changes after upTo, as a watch replays
	// them.
	PageRecords []*domain.RevisionRecord
	PagePrev    map[domain.Revision]*domain.RevisionRecord
}

func TestRepository_AdvanceCompactRevision(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// steps are the revisions advanced to in turn; the current revision
		// is 3.
		steps []int64
		want  int64
	}{
		{name: "raises to a revision below current", steps: []int64{2}, want: 2},
		{name: "clamps at the current revision", steps: []int64{100}, want: 3},
		{name: "never lowers", steps: []int64{3, 1}, want: 3},
		{name: "zero is a no-op", steps: []int64{0}, want: 0},
		{name: "moves forward in steps", steps: []int64{1, 2}, want: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, _ := newRepo(t)
			seedNamespace(t, nsr, "ns")
			ctx := t.Context()

			// Three writes make the current revision 3 on a fresh store.
			mustPutAt(t, repo, "/a", "1", domain.LeaseAssignment{})
			mustPutAt(t, repo, "/a", "2", domain.LeaseAssignment{})
			current := mustPutAt(t, repo, "/a", "3", domain.LeaseAssignment{})
			require.Equal(t, int64(3), current, "fixture sanity")

			var got int64

			for _, rev := range tt.steps {
				var err error

				got, err = repo.AdvanceCompactRevision(ctx, rev)
				require.NoError(t, err)
			}

			assert.Equal(t, tt.want, got)

			bounds, err := repo.RevisionBounds(ctx)
			require.NoError(t, err)
			assert.Equal(t, domain.RevisionBounds{Current: current, Compacted: tt.want}, bounds)
		})
	}
}

func TestRepository_PruneHistory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prune brings the store to the scenario's pruned state at upTo.
		prune func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager, revs pruneRevs)
	}{
		{
			name: "advance, then one big batch",
			prune: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager, revs pruneRevs) {
				t.Helper()

				advance(t, repo, revs.upTo())

				done, err := repo.PruneHistory(t.Context(), revs.upTo(), 1000)
				require.NoError(t, err)
				assert.True(t, done, "a batch larger than the history finishes it")
			},
		},
		{
			name: "batches of one",
			prune: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager, revs pruneRevs) {
				t.Helper()

				advance(t, repo, revs.upTo())

				done, err := repo.PruneHistory(t.Context(), revs.upTo(), 1)
				require.NoError(t, err)
				require.False(t, done, "one entry cannot finish the history")

				calls := 1 + pruneUntilDone(t, repo, revs.upTo(), 1)
				assert.GreaterOrEqual(t, calls, len(revs.kept()), "every entry at or below upTo takes a call")
			},
		},
		{
			name: "resumes on a fresh repository after a crash between advance and prune",
			prune: func(t *testing.T, repo *configrepo.Repository, mgr pkgbbolt.Manager, revs pruneRevs) {
				t.Helper()

				advance(t, repo, revs.upTo())

				// A partial batch, then the process dies.
				_, err := repo.PruneHistory(t.Context(), revs.upTo(), 2)
				require.NoError(t, err)

				pruneUntilDone(t, configrepo.NewRepository(mgr), revs.upTo(), 3)
			},
		},
		{
			name: "two runs with a rising boundary",
			prune: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager, revs pruneRevs) {
				t.Helper()

				advance(t, repo, revs.goneDel)
				pruneUntilDone(t, repo, revs.goneDel, 2)

				advance(t, repo, revs.upTo())
				pruneUntilDone(t, repo, revs.upTo(), 2)
			},
		},
		{
			name: "a boundary above the stored compacted revision is capped",
			prune: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager, revs pruneRevs) {
				t.Helper()

				advance(t, repo, revs.upTo())

				// Asking for everything up to current must not touch the
				// history above the compacted revision.
				pruneUntilDone(t, repo, revs.hot5, 1000)
			},
		},
		{
			name: "running again after done is a no-op",
			prune: func(t *testing.T, repo *configrepo.Repository, _ pkgbbolt.Manager, revs pruneRevs) {
				t.Helper()

				advance(t, repo, revs.upTo())
				pruneUntilDone(t, repo, revs.upTo(), 1000)

				done, err := repo.PruneHistory(t.Context(), revs.upTo(), 1000)
				require.NoError(t, err)
				assert.True(t, done)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, mgr := newRepo(t)
			seedNamespace(t, nsr, "ns")
			revs := seedPruneScenario(t, repo)

			before := takePruneView(t, repo, revs.upTo(), revs.hot5)
			want := expectedPruneView(before, revs.kept())

			tt.prune(t, repo, mgr, revs)

			got := takePruneView(t, repo, revs.upTo(), revs.hot5)
			assert.Equal(t, want, got)

			bounds, err := repo.RevisionBounds(t.Context())
			require.NoError(t, err)
			assert.Equal(t, domain.RevisionBounds{Current: revs.hot5, Compacted: revs.upTo()}, bounds)
		})
	}
}

func TestRepository_PruneHistory_PrunedState(t *testing.T) {
	t.Parallel()

	// The generic comparison above derives the expectation from the store
	// itself; this pins the result in absolute terms.
	repo, nsr, _ := newRepo(t)
	seedNamespace(t, nsr, "ns")
	revs := seedPruneScenario(t, repo)
	ctx := t.Context()

	advance(t, repo, revs.upTo())
	pruneUntilDone(t, repo, revs.upTo(), 1000)

	tests := []struct {
		path string
		want []int64
	}{
		// hot3 is at the boundary, so hot2, which it superseded, stays until
		// the boundary passes it.
		{path: "/hot", want: []int64{revs.hot2, revs.hot3, revs.hot4, revs.hot5}},
		{path: "/cold", want: []int64{revs.cold}},
		{path: "/late", want: []int64{revs.late, revs.lateDel}},
		{path: "/gone", want: nil},
	}

	for _, tt := range tests {
		records, err := repo.ListKeyRevisions(ctx, "ns", tt.path)
		require.NoError(t, err)
		assert.Equal(t, tt.want, recordMains(records), tt.path)
	}

	all, err := repo.ListRevisionRecords(ctx, 0, 1000, false)
	require.NoError(t, err)
	assert.Equal(t, revs.kept(), recordMains(all.Records))

	atBoundary, _, err := repo.RangeQuery(ctx, domaintest.NamespaceKeyRange("ns"), 0, revs.upTo(), false)
	require.NoError(t, err)
	assert.Equal(t, []*domain.KVPair{
		nsKV("/cold", "c1", revs.cold, revs.cold, 1, 0),
		nsKV("/hot", "v3", revs.hot1, revs.hot3, 3, 0),
		nsKV("/late", "l1", revs.late, revs.late, 1, 0),
	}, atBoundary)

	hist, err := repo.GetConfigHistory(ctx, "/hot", "ns", 100)
	require.NoError(t, err)
	require.Len(t, hist, 4)

	for _, h := range hist {
		assert.Equal(t, domain.EventTypeUpdated, h.EventType, "revision %d", h.Revision)
		assert.False(t, h.Timestamp.IsZero(), "revision %d keeps its changelog timestamp", h.Revision)
	}
}

func TestRepository_PruneHistory_KeyChangedTwiceInOneTransaction(t *testing.T) {
	t.Parallel()

	repo, nsr, mgr := newRepo(t)
	seedNamespace(t, nsr, "ns")
	ctx := t.Context()

	var main int64

	err := mgr.WithTx(ctx, func(ctx context.Context) error {
		_, rev, err := repo.PutKey(ctx, "ns", "/a", []byte("a1"), domain.LeaseAssignment{})
		if err != nil {
			return err
		}

		main = rev
		_, _, err = repo.PutKey(ctx, "ns", "/a", []byte("a2"), domain.LeaseAssignment{})

		return err
	})
	require.NoError(t, err)

	after := mustPutAt(t, repo, "/a", "a3", domain.LeaseAssignment{})
	later := mustPutAt(t, repo, "/a", "a4", domain.LeaseAssignment{})

	// At the boundary, the transaction's changes all stay: a watch starting at
	// the compacted revision receives each of them.
	advance(t, repo, main)
	pruneUntilDone(t, repo, main, 1000)

	records, err := repo.ListKeyRevisions(ctx, "ns", "/a")
	require.NoError(t, err)
	assert.Equal(t, []domain.Revision{
		{Main: main},
		{Main: main, Sub: 1},
		{Main: after},
		{Main: later},
	}, recordRevs(records), "changes at the boundary are kept whole")

	advance(t, repo, after)
	pruneUntilDone(t, repo, after, 1000)

	records, err = repo.ListKeyRevisions(ctx, "ns", "/a")
	require.NoError(t, err)
	assert.Equal(t, []*domain.RevisionRecord{
		{
			Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
			Rev:       domain.Revision{Main: main, Sub: 1},
			Value:     []byte("a2"),
			Version:   2,
			CreateRev: main,
			PrevRev:   domain.Revision{Main: main},
		},
		{
			Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
			Rev:       domain.Revision{Main: after},
			Value:     []byte("a3"),
			Version:   3,
			CreateRev: main,
			PrevRev:   domain.Revision{Main: main, Sub: 1},
		},
		{
			Key:       domain.KeyRef{Namespace: "ns", Path: "/a"},
			Rev:       domain.Revision{Main: later},
			Value:     []byte("a4"),
			Version:   4,
			CreateRev: main,
			PrevRev:   domain.Revision{Main: after},
		},
	}, records, "only the later change of the transaction survives, kept by the change at the boundary")

	all, err := repo.ListRevisionRecords(ctx, 0, 1000, false)
	require.NoError(t, err)
	assert.Equal(t, records, all.Records, "the earlier change's changelog entry goes with its record")

	atBoundary, _, err := repo.RangeQuery(ctx, nsKey("/a"), 0, after, false)
	require.NoError(t, err)
	assert.Equal(t, []*domain.KVPair{nsKV("/a", "a3", main, after, 3, 0)}, atBoundary)
}

// TestRepository_PruneHistory_CompactRevisionStaysReplayable is the regression
// for pruning the changes at the compacted revision itself: a watch may start
// there, so a delete at the boundary must still replay until the boundary
// moves past it.
func TestRepository_PruneHistory_CompactRevisionStaysReplayable(t *testing.T) {
	t.Parallel()

	repo, nsr, _ := newRepo(t)
	seedNamespace(t, nsr, "ns")
	ctx := t.Context()

	created := mustPutAt(t, repo, "/a", "a1", domain.LeaseAssignment{})
	deleted := mustDeleteAt(t, repo, nsKey("/a"))
	next := mustPutAt(t, repo, "/b", "b1", domain.LeaseAssignment{})

	tombstone := &domain.RevisionRecord{
		Key:     domain.KeyRef{Namespace: "ns", Path: "/a"},
		Rev:     domain.Revision{Main: deleted},
		Deleted: true,
		PrevRev: domain.Revision{Main: created},
	}

	tests := []struct {
		name       string
		boundary   int64
		wantReplay []*domain.RevisionRecord
		wantRevs   []int64
	}{
		{
			name:       "delete at the compacted revision still replays",
			boundary:   deleted,
			wantReplay: []*domain.RevisionRecord{tombstone},
			wantRevs:   []int64{created, deleted},
		},
		{
			name:     "boundary past the delete discards it",
			boundary: next,
			wantRevs: nil,
		},
	}

	// The cases run in order on one store: the boundary only rises.
	for _, tt := range tests {
		advance(t, repo, tt.boundary)
		pruneUntilDone(t, repo, tt.boundary, 1000)

		page, err := repo.ListRevisionRecords(ctx, deleted-1, 1000, false)
		require.NoError(t, err, tt.name)

		var replayed []*domain.RevisionRecord

		for _, rec := range page.Records {
			if rec.Key.Path == "/a" {
				replayed = append(replayed, rec)
			}
		}

		assert.Equal(t, tt.wantReplay, replayed, tt.name)

		records, err := repo.ListKeyRevisions(ctx, "ns", "/a")
		require.NoError(t, err, tt.name)
		assert.Equal(t, tt.wantRevs, recordMains(records), tt.name)
	}
}

func TestRepository_PruneHistory_NothingToDo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		upTo  int64
		limit int
		// compact is the revision advanced to before pruning; zero leaves the
		// store uncompacted.
		compact int64
	}{
		{name: "nothing compacted yet", upTo: 3, limit: 100, compact: 0},
		{name: "zero boundary", upTo: 0, limit: 100, compact: 3},
		{name: "zero limit", upTo: 3, limit: 0, compact: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, nsr, _ := newRepo(t)
			seedNamespace(t, nsr, "ns")
			mustPutAt(t, repo, "/a", "1", domain.LeaseAssignment{})
			mustPutAt(t, repo, "/a", "2", domain.LeaseAssignment{})
			mustPutAt(t, repo, "/a", "3", domain.LeaseAssignment{})

			if tt.compact > 0 {
				advance(t, repo, tt.compact)
			}

			before := takePruneView(t, repo, 1, 3)

			done, err := repo.PruneHistory(t.Context(), tt.upTo, tt.limit)
			require.NoError(t, err)
			assert.True(t, done)
			assert.Equal(t, before, takePruneView(t, repo, 1, 3), "nothing is discarded")
		})
	}
}

// TestRepository_PruneHistory_KeysDistinctOnlyInInvalidUTF8 is the regression
// for changelog entries naming a key by a JSON string: "/\xff" is stored as
// "/�", the name of another key, so pruning the change to "/\xff" removed
// the other key's record and a watch replayed it under the wrong key.
func TestRepository_PruneHistory_KeysDistinctOnlyInInvalidUTF8(t *testing.T) {
	t.Parallel()

	const (
		valid   = "/�"
		invalid = "/\xff"
	)

	repo, nsr, _ := newRepo(t)
	seedNamespace(t, nsr, "ns")
	ctx := t.Context()

	validRev := mustPutAt(t, repo, valid, "valid", domain.LeaseAssignment{})
	invalidRev := mustPutAt(t, repo, invalid, "invalid", domain.LeaseAssignment{})
	mustPutAt(t, repo, "/z", "z1", domain.LeaseAssignment{})
	compacted := mustPutAt(t, repo, "/z", "z2", domain.LeaseAssignment{})
	mustPutAt(t, repo, "/z", "z3", domain.LeaseAssignment{})

	wantReplay := []*domain.RevisionRecord{
		{
			Key:       domain.KeyRef{Namespace: "ns", Path: valid},
			Rev:       domain.Revision{Main: validRev},
			Value:     []byte("valid"),
			Version:   1,
			CreateRev: validRev,
		},
		{
			Key:       domain.KeyRef{Namespace: "ns", Path: invalid},
			Rev:       domain.Revision{Main: invalidRev},
			Value:     []byte("invalid"),
			Version:   1,
			CreateRev: invalidRev,
		},
	}

	replay := func(t *testing.T) []*domain.RevisionRecord {
		t.Helper()

		page, err := repo.ListRevisionRecords(ctx, validRev-1, 2, false)
		require.NoError(t, err)

		return page.Records
	}

	assert.Equal(t, wantReplay, replay(t), "a watch replays each change under its exact key")

	advance(t, repo, compacted)
	pruneUntilDone(t, repo, compacted, 1000)

	assert.Equal(t, wantReplay, replay(t), "both changes are each key's newest, so pruning keeps them")

	for _, tt := range []struct {
		path string
		want []int64
	}{
		{path: valid, want: []int64{validRev}},
		{path: invalid, want: []int64{invalidRev}},
	} {
		records, err := repo.ListKeyRevisions(ctx, "ns", tt.path)
		require.NoError(t, err)
		assert.Equal(t, tt.want, recordMains(records), "records of %q", tt.path)
	}

	kvs, _, err := repo.RangeQuery(ctx, domaintest.NamespaceKeyRange("ns"), 0, compacted, false)
	require.NoError(t, err)
	assert.Equal(t, []*domain.KVPair{
		nsKV("/z", "z2", compacted-1, compacted, 2, 0),
		nsKV(valid, "valid", validRev, validRev, 1, 0),
		nsKV(invalid, "invalid", invalidRev, invalidRev, 1, 0),
	}, kvs, "a read at the compacted revision still sees both keys")
}

// seedPruneScenario writes the prune scenario to namespace "ns":
//
//	/hot   written five times, three of them at or below upTo
//	/cold  written once, long before upTo
//	/late  written before upTo, deleted after it
//	/gone  written and deleted, both at or below upTo
func seedPruneScenario(t *testing.T, repo *configrepo.Repository) pruneRevs {
	t.Helper()

	var r pruneRevs

	r.hot1 = mustPutAt(t, repo, "/hot", "v1", domain.LeaseAssignment{})
	r.cold = mustPutAt(t, repo, "/cold", "c1", domain.LeaseAssignment{})
	r.late = mustPutAt(t, repo, "/late", "l1", domain.LeaseAssignment{})
	r.hot2 = mustPutAt(t, repo, "/hot", "v2", domain.LeaseAssignment{})
	r.gone = mustPutAt(t, repo, "/gone", "g1", domain.LeaseAssignment{})
	r.goneDel = mustDeleteAt(t, repo, nsKey("/gone"))
	r.hot3 = mustPutAt(t, repo, "/hot", "v3", domain.LeaseAssignment{})
	r.lateDel = mustDeleteAt(t, repo, nsKey("/late"))
	r.hot4 = mustPutAt(t, repo, "/hot", "v4", domain.LeaseAssignment{})
	r.hot5 = mustPutAt(t, repo, "/hot", "v5", domain.LeaseAssignment{})

	return r
}

func takePruneView(t *testing.T, repo *configrepo.Repository, upTo, current int64) pruneView {
	t.Helper()

	ctx := t.Context()
	v := pruneView{
		Records:   map[string][]*domain.RevisionRecord{},
		Histories: map[string][]*domain.HistoryEntry{},
		Range:     map[int64][]*domain.KVPair{},
	}

	for _, path := range prunePaths {
		records, err := repo.ListKeyRevisions(ctx, "ns", path)
		require.NoError(t, err)

		v.Records[path] = records

		hist, err := repo.GetConfigHistory(ctx, path, "ns", 100)
		require.NoError(t, err)

		v.Histories[path] = hist
	}

	all, err := repo.ListRevisionRecords(ctx, 0, 1000, false)
	require.NoError(t, err)

	v.Changes = all.Records

	for _, rev := range append([]int64{0}, revRange(upTo, current)...) {
		kvs, _, err := repo.RangeQuery(ctx, domaintest.NamespaceKeyRange("ns"), 0, rev, false)
		require.NoError(t, err)

		v.Range[rev] = kvs
	}

	page, err := repo.ListRevisionRecords(ctx, upTo, 1000, true)
	require.NoError(t, err)

	v.PageRecords = page.Records
	v.PagePrev = page.Prev

	return v
}

// expectedPruneView is before with only the changes at the kept revisions left;
// every read at or above the boundary is unchanged.
func expectedPruneView(before pruneView, kept []int64) pruneView {
	want := before
	want.Records = map[string][]*domain.RevisionRecord{}
	want.Histories = map[string][]*domain.HistoryEntry{}

	for path, records := range before.Records {
		var keep []*domain.RevisionRecord

		for _, rec := range records {
			if slices.Contains(kept, rec.Rev.Main) {
				keep = append(keep, rec)
			}
		}

		want.Records[path] = keep
	}

	for path, hist := range before.Histories {
		// GetConfigHistory answers an empty, non-nil slice.
		keep := []*domain.HistoryEntry{}

		for _, h := range hist {
			if slices.Contains(kept, h.Revision) {
				keep = append(keep, h)
			}
		}

		want.Histories[path] = keep
	}

	want.Changes = nil

	for _, c := range before.Changes {
		if slices.Contains(kept, c.Rev.Main) {
			want.Changes = append(want.Changes, c)
		}
	}

	return want
}

func advance(t *testing.T, repo *configrepo.Repository, rev int64) {
	t.Helper()

	got, err := repo.AdvanceCompactRevision(t.Context(), rev)
	require.NoError(t, err)
	require.Equal(t, rev, got)
}

// pruneUntilDone calls PruneHistory until it reports done and returns how many
// calls that took.
func pruneUntilDone(t *testing.T, repo *configrepo.Repository, upTo int64, limit int) int {
	t.Helper()

	for calls := 1; calls <= 1000; calls++ {
		done, err := repo.PruneHistory(t.Context(), upTo, limit)
		require.NoError(t, err)

		if done {
			return calls
		}
	}

	t.Fatal("PruneHistory never reported done")

	return 0
}

func recordMains(records []*domain.RevisionRecord) []int64 {
	if len(records) == 0 {
		return nil
	}

	mains := make([]int64, 0, len(records))
	for _, rec := range records {
		mains = append(mains, rec.Rev.Main)
	}

	return mains
}

func recordRevs(records []*domain.RevisionRecord) []domain.Revision {
	revs := make([]domain.Revision, 0, len(records))
	for _, rec := range records {
		revs = append(revs, rec.Rev)
	}

	return revs
}

func revRange(from, to int64) []int64 {
	var revs []int64
	for r := from; r <= to; r++ {
		revs = append(revs, r)
	}

	return revs
}
