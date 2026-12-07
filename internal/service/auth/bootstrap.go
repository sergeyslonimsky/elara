package auth

//go:generate mockgen -destination=mocks/service_mock.go -package=auth_mock -source=bootstrap.go

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// PassthroughEmail is the synthetic user used when UI auth is disabled. It is
// seeded into the superadmin group during BootstrapPassthrough so that "no
// auth" requests still pass enforcement uniformly through the groups model —
// no direct user->role g-rule is needed.
const PassthroughEmail = "local-admin@elara.internal"

type (
	// bootstrapUserService is the narrow surface the bootstrap procedure
	// consumes from UserService. It is intentionally smaller than the full
	// UserService API — bootstrap only ever creates the seed admin or syncs
	// its identities/System flag, never the rest of the lifecycle.
	//
	// BootstrapSync is the bypass path for syncing config-driven changes on a
	// system user (e.g. SUPERADMIN_USERNAME rename). API-facing Update would
	// reject those mutations per EL-50 §6.2 inv 8.
	bootstrapUserService interface {
		GetByIdentity(ctx context.Context, provider, subject string) (*domain.User, error)
		GetSystemUser(ctx context.Context) (*domain.User, error)
		Create(ctx context.Context, user *domain.User) error
		BootstrapSync(ctx context.Context, user *domain.User) error
	}

	groupStore interface {
		Get(ctx context.Context, name string) (*domain.Group, error)
		Create(ctx context.Context, group *domain.Group) error
		Update(ctx context.Context, group *domain.Group) error
	}

	policyStore interface {
		AddPolicyCtx(ctx context.Context, sec, ptype string, rule []string) error
	}
)

// AdminBootstrap manages the system superadmin identity. It is the single place
// that writes root permissions; it ensures the group, the (optional) user, and
// the break-glass wildcard policy rule exist and are correctly linked.
type AdminBootstrap struct {
	txm      storage.Manager
	users    bootstrapUserService
	groups   groupStore
	policies policyStore
}

// NewAdminBootstrap returns a bootstrap helper backed by the given repositories.
func NewAdminBootstrap(
	txm storage.Manager,
	users bootstrapUserService,
	groups groupStore,
	policies policyStore,
) *AdminBootstrap {
	return &AdminBootstrap{
		txm:      txm,
		users:    users,
		groups:   groups,
		policies: policies,
	}
}

// BootstrapBasic seeds the system for basic-auth: group + policy + a local
// admin user with the given credentials, added to the superadmin group.
func (a *AdminBootstrap) BootstrapBasic(ctx context.Context, username, password string) error {
	if err := a.txm.WithTx(ctx, func(ctx context.Context) error {
		if err := a.ensureSuperAdminGroup(ctx); err != nil {
			return err
		}

		if err := a.ensureSuperAdminPolicy(ctx); err != nil {
			return err
		}

		return a.ensureBasicAdminUser(ctx, username, password)
	}); err != nil {
		return fmt.Errorf("bootstrap basic: %w", err)
	}

	return nil
}

// BootstrapOIDC seeds the system for OIDC: superadmin group + wildcard
// policy + a placeholder system user whose Email equals adminEmail and whose
// Identities slice is intentionally empty. The first OIDC login matching
// adminEmail flows through linkOIDCByEmail in the auth usecase, which attaches
// the (provider, sub) identity to this placeholder and EnsureMember promotes
// it into the superadmin group. Without the placeholder, the email-fallback
// lookup misses and the first login is rejected with ErrIdentityNotProvisioned.
func (a *AdminBootstrap) BootstrapOIDC(ctx context.Context, adminEmail string) error {
	if err := a.txm.WithTx(ctx, func(ctx context.Context) error {
		if err := a.ensureSuperAdminGroup(ctx); err != nil {
			return err
		}

		if err := a.ensureSuperAdminPolicy(ctx); err != nil {
			return err
		}

		return a.ensureOIDCAdminUser(ctx, adminEmail)
	}); err != nil {
		return fmt.Errorf("bootstrap oidc: %w", err)
	}

	return nil
}

// BootstrapPassthrough seeds the system for "no auth" mode: group + policy +
// a synthetic placeholder user (PassthroughEmail) added to the superadmin
// group. The passthrough auth interceptor injects this email into every
// request, so enforcement uniformly resolves to superadmin.
func (a *AdminBootstrap) BootstrapPassthrough(ctx context.Context) error {
	if err := a.txm.WithTx(ctx, func(ctx context.Context) error {
		if err := a.ensureSuperAdminGroup(ctx); err != nil {
			return err
		}

		if err := a.ensureSuperAdminPolicy(ctx); err != nil {
			return err
		}

		return a.ensurePassthroughUser(ctx)
	}); err != nil {
		return fmt.Errorf("bootstrap passthrough: %w", err)
	}

	return nil
}

// EnsureMember ensures the given user is a member of the superadmin group.
// userID must be the User.ID (UUID) of an already-provisioned user. It is
// used to elevate the configured OIDC admin after a successful login.
func (a *AdminBootstrap) EnsureMember(ctx context.Context, userID string) error {
	if err := a.txm.WithTx(ctx, func(ctx context.Context) error {
		return a.ensureMembership(ctx, userID)
	}); err != nil {
		return fmt.Errorf("ensure superadmin member: %w", err)
	}

	return nil
}

// ensureSuperAdminGroup creates the superadmin group with System=true if it
// does not yet exist, or upgrades the System flag if a legacy non-system group
// with the canonical name is found.
func (a *AdminBootstrap) ensureSuperAdminGroup(ctx context.Context) error {
	group, err := a.groups.Get(ctx, domain.SystemGroupSuperAdmin)
	if err == nil {
		if !group.System {
			group.System = true
			if err := a.groups.Update(ctx, group); err != nil {
				return fmt.Errorf("update superadmin group system flag: %w", err)
			}
		}

		return nil
	}

	if !errors.Is(err, storage.ErrResourceNotFound) {
		return fmt.Errorf("lookup superadmin group: %w", err)
	}

	now := time.Now().UTC()
	group = &domain.Group{
		Name:      domain.SystemGroupSuperAdmin,
		System:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if err := a.groups.Create(ctx, group); err != nil {
		return fmt.Errorf("create superadmin group: %w", err)
	}

	return nil
}

// ensureSuperAdminPolicy writes the break-glass wildcard policy rule for the
// superadmin group if it is missing.
func (a *AdminBootstrap) ensureSuperAdminPolicy(ctx context.Context) error {
	perm := domain.SuperAdminPermission()
	rule := []string{
		domain.GroupResource(domain.SystemGroupSuperAdmin),
		perm.Domain,
		string(perm.Object),
		string(perm.Action),
	}

	if err := a.policies.AddPolicyCtx(ctx, "p", "p", rule); err != nil {
		return fmt.Errorf("add superadmin policy rule: %w", err)
	}

	return nil
}

// ensureBasicAdminUser creates the local basic-auth admin user (or upgrades
// its System flag and syncs the basic identity) and ensures it is a member of
// the superadmin group.
//
// The raw username from SUPERADMIN_USERNAME is normalized through
// domain.NewIdentity once here so that user.Email, the basic-identity
// Subject, and the lookup key used by BasicLogin all share the same
// canonical form. A non-email-shaped username fails fast at startup
// rather than silently locking the operator out of the login flow.
func (a *AdminBootstrap) ensureBasicAdminUser(
	ctx context.Context,
	username, password string,
) error {
	basicIdentity, err := domain.NewIdentity(domain.ProviderBasic, username)
	if err != nil {
		return fmt.Errorf("normalize superadmin username: %w", err)
	}

	user, err := a.users.GetSystemUser(ctx)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("lookup superadmin user: %w", err)
		}

		created, createErr := a.createUser(ctx, basicIdentity, password)
		if createErr != nil {
			return fmt.Errorf("create superadmin user: %w", createErr)
		}

		return a.ensureMembership(ctx, created.ID.String())
	}

	changed := syncBasicIdentity(user, basicIdentity)
	if user.Email != basicIdentity.Subject {
		// Email tracks the basic-identity Subject for the bootstrap admin —
		// both are the "login handle" surfaced to the operator. Keep them in
		// lockstep when SUPERADMIN_USERNAME changes.
		user.Email = basicIdentity.Subject
		changed = true
	}

	if changed {
		if err := a.users.BootstrapSync(ctx, user); err != nil {
			return fmt.Errorf("sync superadmin user: %w", err)
		}
	}

	return a.ensureMembership(ctx, user.ID.String())
}

// ensureOIDCAdminUser creates the placeholder system user that the first
// OIDC login will adopt, or syncs its Email when adminEmail has been rotated
// in config. Membership in the superadmin group is ensured idempotently.
//
// adminEmail is normalized once at function entry so the bbolt-stored
// Email matches the form linkOIDCByEmail uses for lookup (which also
// normalizes the IdP-provided email claim). Without this, an upper-cased
// OIDC_ADMIN_EMAIL would land normalized via Create on first bootstrap,
// then get reverted to raw by the subsequent BootstrapSync diff-check —
// permanently desynchronizing the bbolt user_by_email index from the
// callback lookup. A non-email-shaped adminEmail fails fast at startup.
//
// The placeholder is created with Identities = nil because the OIDC subject
// is not knowable at bootstrap time. linkOIDCByEmail attaches the real
// {ProviderOIDC, sub} identity on the first matching callback, inside the
// same write-tx that observes "no existing oidc identity", so the
// anti-hijack invariant (EL-50 §6.2 inv 9) holds.
func (a *AdminBootstrap) ensureOIDCAdminUser(ctx context.Context, adminEmail string) error {
	normalizedEmail, err := domain.NormalizeEmail(adminEmail)
	if err != nil {
		return fmt.Errorf("normalize superadmin email: %w", err)
	}

	user, err := a.users.GetSystemUser(ctx)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("lookup superadmin user: %w", err)
		}

		now := time.Now().UTC()
		created := &domain.User{
			ID:          uuid.New(),
			Email:       normalizedEmail,
			DisplayName: "Super Admin",
			Status:      domain.UserStatusActive,
			System:      true,
			CreatedAt:   now,
		}

		if err := a.users.Create(ctx, created); err != nil {
			return fmt.Errorf("create superadmin user: %w", err)
		}

		return a.ensureMembership(ctx, created.ID.String())
	}

	if user.Email != normalizedEmail {
		user.Email = normalizedEmail
		if err := a.users.BootstrapSync(ctx, user); err != nil {
			return fmt.Errorf("sync superadmin user: %w", err)
		}
	}

	return a.ensureMembership(ctx, user.ID.String())
}

// syncBasicIdentity updates or adds the basic-auth identity entry in the
// user's identity list when the subject has changed or is absent.
// Returns true if the slice was modified. The identity must already be
// normalized — callers go through domain.NewIdentity before invoking this.
func syncBasicIdentity(user *domain.User, identity domain.Identity) bool {
	for i, id := range user.Identities {
		if id.Provider == domain.ProviderBasic {
			if id.Subject == identity.Subject {
				return false
			}

			user.Identities[i].Subject = identity.Subject

			return true
		}
	}

	user.Identities = append(user.Identities, identity)

	return true
}

// ensurePassthroughUser creates the synthetic passthrough user with a basic
// identity (per EL-50 §7.3 — "system" is not a login channel) and ensures it
// is a member of the superadmin group. The user is marked System: true; the
// basic identity is what the passthrough interceptor matches at request time.
func (a *AdminBootstrap) ensurePassthroughUser(ctx context.Context) error {
	passthroughIdentity, err := domain.NewIdentity(domain.ProviderBasic, PassthroughEmail)
	if err != nil {
		return fmt.Errorf("normalize passthrough identity: %w", err)
	}

	user, err := a.users.GetByIdentity(ctx, string(passthroughIdentity.Provider), passthroughIdentity.Subject)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("lookup passthrough user: %w", err)
		}

		now := time.Now().UTC()
		user = &domain.User{
			ID:          uuid.New(),
			Email:       passthroughIdentity.Subject,
			DisplayName: "Local Admin",
			Status:      domain.UserStatusActive,
			Identities:  []domain.Identity{passthroughIdentity},
			System:      true,
			CreatedAt:   now,
		}

		if err := a.users.Create(ctx, user); err != nil {
			return fmt.Errorf("create passthrough user: %w", err)
		}
	}

	return a.ensureMembership(ctx, user.ID.String())
}

// ensureMembership writes the user→superadmin g-rule into Casbin. Casbin is
// the source of truth for membership — bbolt's group record only carries
// metadata. Idempotent: casbin.AddPolicy returns (false, nil) when the rule
// already exists. userID is User.ID (UUID), not the email.
func (a *AdminBootstrap) ensureMembership(ctx context.Context, userID string) error {
	if _, err := a.groups.Get(ctx, domain.SystemGroupSuperAdmin); err != nil {
		return fmt.Errorf("lookup superadmin group for membership: %w", err)
	}

	rule := []string{
		userID,
		domain.GroupResource(domain.SystemGroupSuperAdmin),
		domain.MembershipDomain,
	}

	if err := a.policies.AddPolicyCtx(ctx, "g", "g", rule); err != nil {
		return fmt.Errorf("add superadmin membership rule: %w", err)
	}

	return nil
}

// createUser persists the basic-auth superadmin user. The identity is
// constructed by the caller via domain.NewIdentity so its Subject is
// already in the canonical normalized form; user.Email mirrors it.
func (a *AdminBootstrap) createUser(
	ctx context.Context,
	identity domain.Identity,
	password string,
) (*domain.User, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return nil, fmt.Errorf("hash superadmin password: %w", err)
	}

	now := time.Now().UTC()
	user := &domain.User{
		ID:                     uuid.New(),
		Email:                  identity.Subject,
		DisplayName:            "Super Admin",
		Status:                 domain.UserStatusActive,
		Identities:             []domain.Identity{identity},
		PasswordHash:           hash,
		PasswordChangeRequired: true,
		System:                 true,
		CreatedAt:              now,
	}

	if err := a.users.Create(ctx, user); err != nil {
		return nil, fmt.Errorf("create superadmin user: %w", err)
	}

	return user, nil
}
