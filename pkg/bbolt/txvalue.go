package bbolt

import "context"

// txScopeKey is the private context key of the per-transaction value store.
// It is installed next to txKey by runTx, so the two always travel together.
type txScopeKey struct{}

// txScope holds the values that live exactly as long as one transaction.
//
// Not guarded by a mutex: a transaction is driven by one goroutine at a time,
// and bbolt permits a single writer.
type txScope struct {
	values map[any]any
}

// TxValue returns the value kept under key for the transaction carried by ctx,
// creating it with create on first use within that transaction. ok is false
// when ctx carries no transaction; the caller then has no scope to share and
// must treat the call as its own unit of work.
//
// Nested WithTx / WithReadTx flatten, so every caller inside the outermost
// boundary sees the same value. The value is discarded with the transaction,
// whether it commits or rolls back — which is what makes it safe to cache
// state derived from writes that a rollback undoes.
//
// key follows the context.WithValue convention: an unexported type of the
// calling package, so no two packages share an entry by accident.
func TxValue[T any](ctx context.Context, key any, create func() T) (T, bool) {
	scope, ok := ctx.Value(txScopeKey{}).(*txScope)
	if !ok {
		var zero T

		return zero, false
	}

	if v, found := scope.values[key]; found {
		if typed, isT := v.(T); isT {
			return typed, true
		}
	}

	if scope.values == nil {
		scope.values = make(map[any]any, 1)
	}

	v := create()
	scope.values[key] = v

	return v, true
}
