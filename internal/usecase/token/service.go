package token

//go:generate mockgen -destination=mocks/service_mock.go -package=token_mock -source=service.go

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/authz"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

const (
	tokenPrefix    = "elara_"
	tokenRandBytes = 32

	// maxUsernameAttempts bounds the regenerate-on-collision loop. With a
	// 30-bit suffix a single collision is already improbable; five in a row
	// means something is wrong (e.g. a broken random source).
	maxUsernameAttempts = 5
)

type (
	pdp interface {
		Has(principal string, perm domain.Permission) bool
		HasNamespace(actor, name string, action domain.Action) bool
		EffectiveDomains(
			principal string,
			object domain.Object,
			action domain.Action,
		) authz.DomainSet
	}

	store interface {
		Create(ctx context.Context, token *domain.Token) error
		List(
			ctx context.Context,
			filter domain.TokenFilter,
			params domain.TokenListParams,
		) ([]*domain.Token, int, error)
		Delete(ctx context.Context, id string) error
		GetByID(ctx context.Context, id string) (*domain.Token, error)
		GetByUsername(ctx context.Context, username string) (*domain.Token, error)
		GetByHash(ctx context.Context, hash string) (*domain.Token, error)
		UpdateLastUsed(ctx context.Context, tokenHash, ip string, at time.Time) error
		SetUsername(ctx context.Context, id, username string) error
		ListAll(ctx context.Context) ([]*domain.Token, error)
	}
)

type Service struct {
	txm   storage.Manager
	pdp   pdp
	store store

	// recording holds the hashes of tokens whose use is being written right
	// now, so that concurrent requests of a busy token open one write
	// transaction when its record comes due, not one each.
	recording sync.Map
}

// New returns the token usecase. txm owns the transaction boundary of the
// multi-step writes (username uniqueness check + record + indexes); store
// joins whatever transaction the ctx carries.
func New(txm storage.Manager, pdp pdp, store store) *Service {
	return &Service{
		txm:   txm,
		pdp:   pdp,
		store: store,
	}
}

func generateRawToken() (string, string, error) {
	bytes := make([]byte, tokenRandBytes)

	if _, err := rand.Read(bytes); err != nil {
		return "", "", fmt.Errorf("generate token bytes: %w", err)
	}

	raw := tokenPrefix + base64.RawURLEncoding.EncodeToString(bytes)

	return raw, HashRawToken(raw), nil
}

// HashRawToken returns the SHA-256 hex digest under which a raw token is
// stored. Exported so the etcd interceptor hashes exactly the same way.
//
// A fast, unsalted hash is deliberate, not an oversight: the input is 256
// bits from crypto/rand, not a human-chosen password, so there is nothing to
// brute-force or look up in a dictionary — the cost of bcrypt/argon2 buys no
// security here. And the digest must be deterministic, because every etcd
// RPC finds its token by hash; a salted slow hash would make that lookup
// impossible and add its cost to every call.
func HashRawToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))

	return hex.EncodeToString(sum[:])
}

// generateUsernameSuffix returns TokenUsernameSuffixLen lowercase base32
// characters (a-z, 2-7) — about 30 bits, enough that collisions are a
// retry, not a design concern.
func generateUsernameSuffix() string {
	return strings.ToLower(rand.Text()[:domain.TokenUsernameSuffixLen])
}
