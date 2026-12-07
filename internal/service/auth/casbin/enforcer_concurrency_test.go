package casbin_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/service/auth/casbin"
)

// Checks read the shared in-memory model while committed writes update it.
// Under -race this fails if the enforcer does not serialize the two.
func TestEnforcer_ConcurrentChecksDuringWrites(t *testing.T) {
	t.Parallel()

	const (
		readers = 4
		writes  = 50
	)

	e, txm := newTestEnforcerWithTxM(t, [][]string{
		{"p", "group:dev", "ns", "config", "read"},
		{"g", "alice", "group:dev", "*"},
	})

	var (
		done atomic.Bool
		wg   sync.WaitGroup
	)

	for range readers {
		wg.Go(func() {
			// t.Errorf, not require: FailNow must not run off the test goroutine.
			for !done.Load() {
				if _, err := e.Enforce("alice", "ns", "config", "read"); err != nil {
					t.Errorf("enforce: %v", err)

					return
				}

				if _, err := e.GetImplicitPermissionsForUser("alice"); err != nil {
					t.Errorf("get implicit permissions: %v", err)

					return
				}
			}
		})
	}

	for range writes {
		require.NoError(t, e.WriteTx(t.Context(), txm, func(_ context.Context, txe *casbin.TxEnforcer) error {
			if err := txe.AddPolicy("group:dev", "other", "config", "write"); err != nil {
				return err
			}

			return txe.AddRoleForUser("bob", "group:dev", "*")
		}))

		require.NoError(t, e.WriteTx(t.Context(), txm, func(_ context.Context, txe *casbin.TxEnforcer) error {
			if err := txe.RemovePolicy("group:dev", "other", "config", "write"); err != nil {
				return err
			}

			return txe.RemoveRoleForUser("bob", "group:dev", "*")
		}))
	}

	done.Store(true)
	wg.Wait()

	ok, err := e.Enforce("alice", "ns", "config", "read")
	require.NoError(t, err)
	assert.True(t, ok, "the seeded rule survives the churn")
}
