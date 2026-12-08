// Package collection holds the single-bucket CRUD that the bbolt repositories
// share: a record of meta type M stored under a key, read back as domain type D.
//
// It sits under storage/bbolt rather than in pkg/bbolt because it speaks the
// storage sentinels (storage.ErrResourceNotFound, ErrResourceAlreadyExists)
// that pkg/bbolt must not know about.
package collection

import (
	"context"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// Collection is one bucket of JSON-encoded M records presented as D values.
//
// Errors keep the messages the repositories have always returned: a missing or
// taken key reads "<Kind> <label>: <sentinel>" (Create: "<Kind> <label> exists:
// <sentinel>"), and any other failure is wrapped with the operation's prefix
// from Ops.
type Collection[M, D any] struct {
	DBM    bbolt.Manager
	Bucket string
	// Kind names the record in error messages, e.g. "webhook".
	Kind string
	// Label renders a key for error messages; nil prints the key as is.
	Label func(key []byte) string
	// ToDomain converts a stored record; the key is passed for records that
	// keep part of their identity in it.
	ToDomain func(key []byte, m M) D
	// ToMeta converts a value for storage; only Create and Update need it.
	ToMeta func(d D) M
	// Ops overrides the wrap prefix of each operation's non-sentinel errors.
	Ops Ops
}

// Ops holds the wrap prefixes of non-sentinel errors. An empty field defaults
// to "<operation> <Kind>", e.g. "get webhook".
type Ops struct {
	Get, Create, Update, Delete, List string
}

// Get returns the record at key, or storage.ErrResourceNotFound.
//
//nolint:ireturn // D is the caller's type, not an interface chosen here
func (c Collection[M, D]) Get(ctx context.Context, key []byte) (D, error) {
	var zero D

	m, err := bbolt.Get[M](c.DBM.GetQuerier(ctx), c.Bucket, key)
	if errors.Is(err, bbolt.ErrNotFound) {
		return zero, c.notFound(key)
	}

	if err != nil {
		return zero, fmt.Errorf("%s: %w", c.op(c.Ops.Get, "get"), err)
	}

	return c.ToDomain(key, m), nil
}

// Create stores d at key, or returns storage.ErrResourceAlreadyExists when the
// key is taken. The check and the write share one transaction.
func (c Collection[M, D]) Create(ctx context.Context, key []byte, d D) error {
	return c.DBM.WithTx(ctx, func(ctx context.Context) error {
		q := c.DBM.GetQuerier(ctx)

		if bbolt.Exists(q, c.Bucket, key) {
			return fmt.Errorf("%s %s exists: %w", c.Kind, c.label(key), storage.ErrResourceAlreadyExists)
		}

		if err := bbolt.Put(q, c.Bucket, key, c.ToMeta(d)); err != nil {
			return fmt.Errorf("%s: %w", c.op(c.Ops.Create, "create"), err)
		}

		return nil
	})
}

// Update overwrites the record at key, or returns storage.ErrResourceNotFound
// when there is none. The check and the write share one transaction.
func (c Collection[M, D]) Update(ctx context.Context, key []byte, d D) error {
	return c.DBM.WithTx(ctx, func(ctx context.Context) error {
		q := c.DBM.GetQuerier(ctx)

		if !bbolt.Exists(q, c.Bucket, key) {
			return c.notFound(key)
		}

		if err := bbolt.Put(q, c.Bucket, key, c.ToMeta(d)); err != nil {
			return fmt.Errorf("%s: %w", c.op(c.Ops.Update, "update"), err)
		}

		return nil
	})
}

// Delete removes the record at key, or returns storage.ErrResourceNotFound
// when there is none. The check and the delete share one transaction.
func (c Collection[M, D]) Delete(ctx context.Context, key []byte) error {
	return c.DBM.WithTx(ctx, func(ctx context.Context) error {
		q := c.DBM.GetQuerier(ctx)

		if !bbolt.Exists(q, c.Bucket, key) {
			return c.notFound(key)
		}

		if err := bbolt.Delete(q, c.Bucket, key); err != nil {
			return fmt.Errorf("%s: %w", c.op(c.Ops.Delete, "delete"), err)
		}

		return nil
	})
}

// List returns every record in key order.
func (c Collection[M, D]) List(ctx context.Context) ([]D, error) {
	var out []D

	err := bbolt.Each(c.DBM.GetQuerier(ctx), c.Bucket, nil, func(key []byte, m M) error {
		out = append(out, c.ToDomain(key, m))

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.op(c.Ops.List, "list"), err)
	}

	return out, nil
}

func (c Collection[M, D]) notFound(key []byte) error {
	return fmt.Errorf("%s %s: %w", c.Kind, c.label(key), storage.ErrResourceNotFound)
}

func (c Collection[M, D]) label(key []byte) string {
	if c.Label == nil {
		return string(key)
	}

	return c.Label(key)
}

func (c Collection[M, D]) op(override, verb string) string {
	if override != "" {
		return override
	}

	return verb + " " + c.Kind
}
