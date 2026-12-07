package bbolt_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

type counterKey struct{}

type counter struct{ n int }

func newCounter() *counter { return &counter{} }

func TestTxValue_NoTransaction(t *testing.T) {
	t.Parallel()

	created := false

	got, ok := bbolt.TxValue(t.Context(), counterKey{}, func() *counter {
		created = true

		return newCounter()
	})

	assert.False(t, ok, "a ctx without a transaction has no scope")
	assert.Nil(t, got)
	assert.False(t, created, "create must not run without a scope to keep the value in")
}

func TestTxValue_SharedAcrossNestedTransactions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		outer func(mgr *bbolt.DBManager, ctx context.Context, fn func(context.Context) error) error
		inner func(mgr *bbolt.DBManager, ctx context.Context, fn func(context.Context) error) error
	}{
		{
			name:  "write in write",
			outer: (*bbolt.DBManager).WithTx,
			inner: (*bbolt.DBManager).WithTx,
		},
		{
			name:  "read in read",
			outer: (*bbolt.DBManager).WithReadTx,
			inner: (*bbolt.DBManager).WithReadTx,
		},
		{
			name:  "read in write",
			outer: (*bbolt.DBManager).WithTx,
			inner: (*bbolt.DBManager).WithReadTx,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := bbolt.NewManager(newTestDB(t, "items"))

			var outerVal, innerVal *counter

			createCalls := 0
			create := func() *counter {
				createCalls++

				return newCounter()
			}

			err := tt.outer(mgr, t.Context(), func(ctx context.Context) error {
				v, ok := bbolt.TxValue(ctx, counterKey{}, create)
				require.True(t, ok)

				v.n++
				outerVal = v

				return tt.inner(mgr, ctx, func(ctx context.Context) error {
					v, ok := bbolt.TxValue(ctx, counterKey{}, create)
					require.True(t, ok)

					v.n++
					innerVal = v

					return nil
				})
			})
			require.NoError(t, err)

			assert.Same(t, outerVal, innerVal, "a nested boundary shares the outer transaction's value")
			assert.Equal(t, 2, innerVal.n)
			assert.Equal(t, 1, createCalls, "create runs once per transaction")
		})
	}
}

func TestTxValue_FreshValuePerTransaction(t *testing.T) {
	t.Parallel()

	mgr := bbolt.NewManager(newTestDB(t, "items"))

	values := make([]*counter, 0, 2)

	for range 2 {
		err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
			v, ok := bbolt.TxValue(ctx, counterKey{}, newCounter)
			require.True(t, ok)

			v.n++
			values = append(values, v)

			return nil
		})
		require.NoError(t, err)
	}

	require.Len(t, values, 2)
	assert.NotSame(t, values[0], values[1], "each transaction gets its own value")
	assert.Equal(t, 1, values[1].n, "the second transaction does not see the first one's state")
}

func TestTxValue_DiscardedWithRolledBackTransaction(t *testing.T) {
	t.Parallel()

	mgr := bbolt.NewManager(newTestDB(t, "items"))

	var first *counter

	err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
		v, ok := bbolt.TxValue(ctx, counterKey{}, newCounter)
		require.True(t, ok)

		first = v

		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	err = mgr.WithTx(t.Context(), func(ctx context.Context) error {
		v, ok := bbolt.TxValue(ctx, counterKey{}, newCounter)
		require.True(t, ok)
		assert.NotSame(t, first, v, "a rolled-back transaction's value does not leak into the next one")

		return nil
	})
	require.NoError(t, err)
}

func TestTxValue_KeysAreIndependent(t *testing.T) {
	t.Parallel()

	type otherKey struct{}

	mgr := bbolt.NewManager(newTestDB(t, "items"))

	err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
		a, ok := bbolt.TxValue(ctx, counterKey{}, newCounter)
		require.True(t, ok)

		b, ok := bbolt.TxValue(ctx, otherKey{}, newCounter)
		require.True(t, ok)

		assert.NotSame(t, a, b)

		return nil
	})
	require.NoError(t, err)
}
