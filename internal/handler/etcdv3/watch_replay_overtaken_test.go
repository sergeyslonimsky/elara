package etcdv3_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3"
)

// TestWatchServer_Replay_OvertakenByCompaction checks that a replay the
// retention window overtakes between two pages is cancelled the way etcd
// cancels a watcher that falls behind compaction: the first page's events are
// delivered, then the watch ends with the compacted revision, and nothing past
// the gap is sent.
func TestWatchServer_Replay_OvertakenByCompaction(t *testing.T) {
	t.Parallel()

	const (
		fullPage  = 256 // the replay's page size: revisions 2..257
		compacted = 270 // where the store's boundary is by the second page
	)

	records := make([]*domain.RevisionRecord, 0, fullPage+43)
	for rev := int64(2); rev <= 300; rev++ {
		records = append(records, putRecord("default", "/k", rev, 0, "v", rev-1, 2))
	}

	repo := &compactingWatchRepo{
		fakeWatchRepo:  &fakeWatchRepo{rev: 300, compacted: 1, records: records},
		laterCompacted: compacted,
	}
	ws := etcdv3.NewWatchServer(repo, &fakeWatchPublisher{}, testAuthz())

	stream, done, cancel := startNamespaceWatch(t, ws, 2)

	wantResps := 1 + fullPage + 1 // Created, the first page, the cancel
	resps := waitForResps(t, stream, wantResps)

	assert.True(t, resps[0].GetCreated(), "first response must be the Created ack")

	for i, r := range resps[1 : 1+fullPage] {
		assert.Equal(t, int64(i+2), r.GetHeader().GetRevision(), "the first page is delivered before the gap")
	}

	canceled := resps[1+fullPage]
	assert.True(t, canceled.GetCanceled(), "a replay overtaken by compaction is cancelled")
	assert.Equal(t, int64(compacted), canceled.GetCompactRevision())
	assert.Equal(t, int64(1), canceled.GetWatchId())
	assert.Empty(t, canceled.GetEvents(), "nothing past the compacted gap is replayed")

	time.Sleep(20 * time.Millisecond)
	require.Len(t, stream.snapshotResps(), wantResps, "the cancelled watch sends nothing more")

	cancel()
	awaitWatchExit(t, done)
}

// compactingWatchRepo is a fakeWatchRepo whose compacted revision rises to
// laterCompacted after the first page has been read, as the history pruner
// raises it while a long replay is in progress.
type compactingWatchRepo struct {
	*fakeWatchRepo

	laterCompacted int64

	mu    sync.Mutex
	calls int
}

func (r *compactingWatchRepo) ListRevisionRecords(
	ctx context.Context,
	since int64,
	limit int,
	withPrev bool,
) (domain.RevisionPage, error) {
	r.mu.Lock()
	r.calls++
	later := r.calls > 1
	r.mu.Unlock()

	page, err := r.fakeWatchRepo.ListRevisionRecords(ctx, since, limit, withPrev)
	if later {
		page.Bounds.Compacted = r.laterCompacted
	}

	return page, err
}
