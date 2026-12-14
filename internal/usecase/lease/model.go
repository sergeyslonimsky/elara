package lease

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// KeysAuthorizer decides whether the caller may act on a lease that holds
// keys. It is asked about the exact key set the operation acts on, read
// inside the operation's own transaction, so a key attached between a check
// and the act cannot slip past it. A non-nil error aborts the operation and
// is returned wrapped; the caller recognises its own error with errors.Is.
//
// A lease holding no keys is still passed through it, with an empty set.
type KeysAuthorizer func(ctx context.Context, keys []domain.KeyRef) error
