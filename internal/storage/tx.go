package storage

import "context"

// TxRunner opens write transactions. Manager satisfies it, and so does any
// wrapper that adds behaviour around the boundary (the usecases' event
// committer, for one).
type TxRunner interface {
	WithTx(ctx context.Context, callback func(ctx context.Context) error) error
}

// ReadTxRunner opens read-only transactions. Manager satisfies it.
type ReadTxRunner interface {
	WithReadTx(ctx context.Context, callback func(ctx context.Context) error) error
}

// InTx runs fn in a write transaction opened by r and returns fn's result.
//
// It replaces the pattern of declaring a variable before WithTx only for the
// callback to assign it: the result leaves the transaction as a return value,
// and the zero value is returned whenever the transaction fails, so a value
// computed by a rolled-back callback never escapes.
//
// Errors are returned as WithTx returns them; wrap them at the call site.
//
//nolint:ireturn // T is the caller's type, not an interface chosen here
func InTx[T any](ctx context.Context, r TxRunner, fn func(ctx context.Context) (T, error)) (T, error) {
	var out T

	err := r.WithTx(ctx, func(ctx context.Context) error {
		var err error
		out, err = fn(ctx)

		return err
	})
	if err != nil {
		var zero T

		return zero, err
	}

	return out, nil
}

// InReadTx is InTx for a read-only transaction.
//
//nolint:ireturn // T is the caller's type, not an interface chosen here
func InReadTx[T any](ctx context.Context, r ReadTxRunner, fn func(ctx context.Context) (T, error)) (T, error) {
	var out T

	err := r.WithReadTx(ctx, func(ctx context.Context) error {
		var err error
		out, err = fn(ctx)

		return err
	})
	if err != nil {
		var zero T

		return zero, err
	}

	return out, nil
}
