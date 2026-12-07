package pat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Authenticate admits a raw PAT secret presented on the etcd port and returns
// the principal the request runs as. It is called for every request and for
// every stream start, so revoking the PAT or deactivating its owner takes
// effect on the next one.
//
// Every credential failure — not a PAT secret, unknown, revoked or expired
// PAT, owner gone or not active — wraps domain.ErrInvalidToken, with the
// reason in the message for the log. Any other error is infrastructure.
//
// The use is recorded (last used, Used event) at most once per throttle
// window, in a write transaction of its own that is opened only when due.
func (s *Service) Authenticate(ctx context.Context, secret, ip string) (*domain.Principal, error) {
	pat, owner, err := s.resolve(ctx, secret)
	if err != nil {
		return nil, err
	}

	s.markUsed(ctx, pat, ip)

	return principalOf(pat, owner), nil
}

// Login is the PAT branch of the etcd Auth.Authenticate RPC: Authenticate,
// plus the user name the client sent must be the owner's email, compared as
// at login (domain.NormalizeEmail). A mismatch is a credential failure like
// any other.
func (s *Service) Login(ctx context.Context, name, secret, ip string) (*domain.Principal, error) {
	pat, owner, err := s.resolve(ctx, secret)
	if err != nil {
		return nil, err
	}

	if !sameEmail(name, owner.Email) {
		return nil, fmt.Errorf("pat login %s: user name is not the owner's email: %w", pat.ID, domain.ErrInvalidToken)
	}

	s.markUsed(ctx, pat, ip)

	return principalOf(pat, owner), nil
}

// resolve validates secret and loads the PAT's owner from one snapshot,
// refusing an owner who no longer exists or is not active: Casbin does not
// know user status, so this is the only place it is enforced for a PAT.
func (s *Service) resolve(ctx context.Context, secret string) (*domain.PAT, *domain.User, error) {
	var (
		pat   *domain.PAT
		owner *domain.User
	)

	err := s.txm.WithReadTx(ctx, func(ctx context.Context) error {
		var err error

		pat, err = s.pats.Validate(ctx, secret)
		if err != nil {
			return err
		}

		owner, err = s.activeOwner(ctx, pat)

		return err
	})
	if err != nil {
		return nil, nil, fmt.Errorf("authenticate pat: %w", err)
	}

	return pat, owner, nil
}

func (s *Service) activeOwner(ctx context.Context, pat *domain.PAT) (*domain.User, error) {
	id, err := uuid.Parse(pat.UserID)
	if err != nil {
		return nil, fmt.Errorf("pat %s: owner id %q: %w", pat.ID, pat.UserID, domain.ErrInvalidToken)
	}

	owner, err := s.users.GetByID(ctx, id)
	if errors.Is(err, storage.ErrResourceNotFound) || errors.Is(err, domain.ErrNotFound) {
		return nil, fmt.Errorf("pat %s: owner not found: %w", pat.ID, domain.ErrInvalidToken)
	}

	if err != nil {
		return nil, fmt.Errorf("pat %s: get owner: %w", pat.ID, err)
	}

	if owner.Status != domain.UserStatusActive {
		return nil, fmt.Errorf("pat %s: owner is %s: %w", pat.ID, owner.Status, domain.ErrInvalidToken)
	}

	return owner, nil
}

// markUsed records the use when the throttle lets it through. A failure to
// record is logged and does not fail the request: the audit trail lags, the
// credential was valid.
func (s *Service) markUsed(ctx context.Context, pat *domain.PAT, ip string) {
	if !s.pats.UseDue(pat) {
		return
	}

	err := s.txm.WithTx(ctx, func(ctx context.Context) error {
		return s.pats.MarkUsed(ctx, pat.ID, ip)
	})
	if err != nil {
		slog.WarnContext(ctx, "pat: record use failed", "pat_id", pat.ID, "err", err)
	}
}

func principalOf(pat *domain.PAT, owner *domain.User) *domain.Principal {
	return domain.PATPrincipal(domain.PATGrant{
		PATID:      pat.ID,
		OwnerID:    owner.ID.String(),
		OwnerEmail: owner.Email,
		Scope:      pat.Scope,
	})
}

// sameEmail compares a client-supplied user name with the owner's email the
// way login does. An unparsable name never matches.
func sameEmail(name, ownerEmail string) bool {
	normalized, err := domain.NormalizeEmail(name)
	if err != nil {
		return false
	}

	stored, err := domain.NormalizeEmail(ownerEmail)
	if err != nil {
		return false
	}

	return normalized == stored
}
