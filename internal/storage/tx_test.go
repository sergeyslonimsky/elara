package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/storage"
)

var (
	errCallback = errors.New("callback failed")
	errCommit   = errors.New("commit failed")
)

// fakeRunner runs the callback inline and then fails with commitErr, the way
// a commit failing after a successful callback looks to the caller.
type fakeRunner struct {
	commitErr error
}

func (f fakeRunner) WithTx(ctx context.Context, fn func(context.Context) error) error {
	if err := fn(ctx); err != nil {
		return err
	}

	return f.commitErr
}

func (f fakeRunner) WithReadTx(ctx context.Context, fn func(context.Context) error) error {
	return f.WithTx(ctx, fn)
}

func TestInTx(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		commitErr error
		fnErr     error
		want      *int
		wantErr   error
	}{
		{name: "commit returns the callback result", want: new(42)},
		{name: "callback error returns zero", fnErr: errCallback, wantErr: errCallback},
		{name: "commit error returns zero, not the computed value", commitErr: errCommit, wantErr: errCommit},
	}

	run := map[string]func(context.Context, fakeRunner, func(context.Context) (*int, error)) (*int, error){
		"InTx": func(ctx context.Context, r fakeRunner, fn func(context.Context) (*int, error)) (*int, error) {
			return storage.InTx(ctx, r, fn)
		},
		"InReadTx": func(ctx context.Context, r fakeRunner, fn func(context.Context) (*int, error)) (*int, error) {
			return storage.InReadTx(ctx, r, fn)
		},
	}

	for helper, call := range run {
		for _, tt := range tests {
			t.Run(helper+"/"+tt.name, func(t *testing.T) {
				t.Parallel()

				got, err := call(t.Context(), fakeRunner{commitErr: tt.commitErr}, func(context.Context) (*int, error) {
					return new(42), tt.fnErr
				})

				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
					assert.Nil(t, got)

					return
				}

				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			})
		}
	}
}
