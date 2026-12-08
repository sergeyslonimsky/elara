package txevents_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/usecase/txevents"
)

// serialTxm stands in for the store: one writer at a time, a transaction ends
// (commits or rolls back) when its callback returns, and a nested WithTx joins.
type serialTxm struct {
	writer sync.Mutex
}

type inTxKey struct{}

func (m *serialTxm) WithTx(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(inTxKey{}) != nil {
		return fn(ctx)
	}

	m.writer.Lock()
	defer m.writer.Unlock()

	return fn(context.WithValue(ctx, inTxKey{}, true))
}

func (m *serialTxm) WithReadTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

// syncLog is a recorder safe for the concurrent transactions of these tests.
type syncLog struct {
	mu  sync.Mutex
	log []string
}

func (l *syncLog) add(entry string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.log = append(l.log, entry)
}

func (l *syncLog) entries() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]string(nil), l.log...)
}

// overtakeWindow is how long the first transaction's publication waits for the
// second to publish ahead of it. Without ordering the second gets there well
// within it; with ordering it never does, and the wait simply runs out.
const overtakeWindow = 200 * time.Millisecond

func TestCommitter_WithTx_PublishesInCommitOrder(t *testing.T) {
	t.Parallel()

	committer := txevents.NewCommitter(&serialTxm{})
	log := &syncLog{}
	firstPublishing := make(chan struct{})
	secondPublished := make(chan struct{})

	var wg sync.WaitGroup

	wg.Go(func() {
		err := committer.WithTx(t.Context(), func(ctx context.Context) error {
			txevents.Add(ctx, func(context.Context) {
				close(firstPublishing)

				select {
				case <-secondPublished:
				case <-time.After(overtakeWindow):
				}

				log.add("first")
			})

			return nil
		})
		assert.NoError(t, err)
	})

	<-firstPublishing

	err := committer.WithTx(t.Context(), func(ctx context.Context) error {
		txevents.Add(ctx, func(context.Context) {
			log.add("second")
			close(secondPublished)
		})

		return nil
	})
	require.NoError(t, err)

	wg.Wait()

	assert.Equal(t, []string{"first", "second"}, log.entries())
}

func TestCommitter_WithTx_ReleasesOrderWhenNothingIsPublished(t *testing.T) {
	t.Parallel()

	errFailed := errors.New("failed")

	tests := []struct {
		name    string
		first   func(ctx context.Context, c *txevents.Committer, log *syncLog) error
		wantErr error
		wantLog []string
	}{
		{
			name: "failed transaction publishes nothing",
			first: func(ctx context.Context, c *txevents.Committer, log *syncLog) error {
				return c.WithTx(ctx, func(ctx context.Context) error {
					txevents.Add(ctx, func(context.Context) { log.add("first") })

					return errFailed
				})
			},
			wantErr: errFailed,
			wantLog: []string{"second"},
		},
		{
			name: "nested transactions publish once, after the outer one",
			first: func(ctx context.Context, c *txevents.Committer, log *syncLog) error {
				return c.WithTx(ctx, func(ctx context.Context) error {
					txevents.Add(ctx, func(context.Context) { log.add("outer") })

					return c.WithTx(ctx, func(ctx context.Context) error {
						txevents.Add(ctx, func(context.Context) { log.add("inner") })

						return nil
					})
				})
			},
			wantLog: []string{"outer", "inner", "second"},
		},
		{
			name: "transaction without notifications",
			first: func(ctx context.Context, c *txevents.Committer, _ *syncLog) error {
				return c.WithTx(ctx, func(context.Context) error { return nil })
			},
			wantLog: []string{"second"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			committer := txevents.NewCommitter(&serialTxm{})
			log := &syncLog{}

			err := tt.first(t.Context(), committer, log)
			require.ErrorIs(t, err, tt.wantErr)

			done := make(chan error, 1)
			go func() {
				done <- committer.WithTx(t.Context(), func(ctx context.Context) error {
					txevents.Add(ctx, func(context.Context) { log.add("second") })

					return nil
				})
			}()

			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(time.Second):
				require.FailNow(t, "the next transaction is still waiting for the publication order")
			}

			assert.Equal(t, tt.wantLog, log.entries())
		})
	}
}
