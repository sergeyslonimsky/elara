package service

import (
	"context"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth"
	"github.com/sergeyslonimsky/elara/internal/service/auth/casbin"
	"github.com/sergeyslonimsky/elara/internal/service/auth/clicode"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/service/authz"
	"github.com/sergeyslonimsky/elara/internal/service/schemavalidator"
	authuc "github.com/sergeyslonimsky/elara/internal/usecase/auth"
	authretentionuc "github.com/sergeyslonimsky/elara/internal/usecase/authretention"
	clientsuc "github.com/sergeyslonimsky/elara/internal/usecase/clients"
	cliloginuc "github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
	dashboarduc "github.com/sergeyslonimsky/elara/internal/usecase/dashboard"
	etcdauthuc "github.com/sergeyslonimsky/elara/internal/usecase/etcdauth"
	filteruc "github.com/sergeyslonimsky/elara/internal/usecase/filter"
	groupuc "github.com/sergeyslonimsky/elara/internal/usecase/group"
	leaseuc "github.com/sergeyslonimsky/elara/internal/usecase/lease"
	nsuc "github.com/sergeyslonimsky/elara/internal/usecase/namespace"
	patuc "github.com/sergeyslonimsky/elara/internal/usecase/pat"
	profileuc "github.com/sergeyslonimsky/elara/internal/usecase/profile"
	retentionuc "github.com/sergeyslonimsky/elara/internal/usecase/retention"
	schemauc "github.com/sergeyslonimsky/elara/internal/usecase/schema"
	sessionuc "github.com/sergeyslonimsky/elara/internal/usecase/session"
	tokenuc "github.com/sergeyslonimsky/elara/internal/usecase/token"
	transferuc "github.com/sergeyslonimsky/elara/internal/usecase/transfer"
	"github.com/sergeyslonimsky/elara/internal/usecase/txevents"
	useruc "github.com/sergeyslonimsky/elara/internal/usecase/user"
	webhookuc "github.com/sergeyslonimsky/elara/internal/usecase/webhook"
)

// Services bundles every application service. One field per domain — handlers
// take whichever ones they need. Auth is nil when UI auth is disabled.
type Services struct {
	Config    *configuc.Service
	Namespace *nsuc.Service
	Schema    *schemauc.Service
	Clients   *clientsuc.Service
	Dashboard *dashboarduc.Service
	Transfer  *transferuc.Service
	Webhook   *webhookuc.Service
	Profile   *profileuc.Service
	User      *useruc.Service
	Group     *groupuc.Service
	Token     *tokenuc.Service
	PAT       *patuc.Service
	Session   *sessionuc.Service
	// EtcdAuth describes users, groups and permissions for etcd's read-only
	// Auth RPCs. It does no authorization of its own.
	EtcdAuth *etcdauthuc.Service
	Auth     *authuc.Service
	// CLILogin is the elara CLI's browser login. Nil whenever Auth is.
	CLILogin *cliloginuc.Service
	Filter   *filteruc.Service
	Lease    *leaseuc.Service

	// LeaseExpirer is started by cmd/service/main.go. Without it leases are
	// granted and renewed but never expire, so keys attached to one outlive
	// their TTL.
	LeaseExpirer *leaseuc.Expirer

	// HistoryPruner is started by cmd/service/main.go. It keeps the newest
	// cfg.History.RetainRevisions revisions; with none configured its Run
	// returns at once and the history grows without bound.
	HistoryPruner *retentionuc.Pruner

	// AuthRetentionPurger is started by cmd/service/main.go. It deletes ended
	// sessions and old session and PAT events per cfg.AuthRetention; without
	// it they accumulate forever.
	AuthRetentionPurger *authretentionuc.Purger

	// Authz is the shared per-RPC authorization gate used by v2 handlers.
	// It is exposed on Services so V2Handlers wiring can pass it into each
	// handler that needs Require(...).
	Authz *authz.Authz

	// PATPermissions answers a PAT owner's rights on the etcd port. Unlike
	// the shared PDP it never skips checks: defense in depth, independent of
	// the config validation that keeps skip-permissions and PATs apart.
	PATPermissions *authz.PDP

	// AdminBootstrap is exposed so cmd/service/main.go can run the idempotent
	// superadmin seed before the HTTP/gRPC listeners come up. Lives on Services
	// rather than Manager because it depends on the same repos as the usecases.
	AdminBootstrap *auth.AdminBootstrap
}

// NewServices constructs every domain service. Pure wiring: no DB writes,
// no policy seeding — those live in Bootstrap.
func NewServices(
	ctx context.Context,
	a *Adapters,
	cfg config.Config,
	enforcer *casbin.Enforcer,
	sessionSvc *sessions.Service,
) (*Services, error) {
	schemaValidator := schemavalidator.New(a.SchemaRepo)

	skipPermissions := cfg.ShouldSkipPermissionsForUI()
	pdp := authz.NewPDP(enforcer, authz.WithSkipPermissions(skipPermissions))
	pap := authz.NewPAP(enforcer, a.StorageManager)
	scope := authz.NewScope(pdp, pap, a.AuthGroups)
	authzSvc := authz.NewAuthz(pdp)
	userSvc := auth.NewUserService(a.AuthUsers)
	adminBootstrap := auth.NewAdminBootstrap(a.StorageManager, userSvc, a.AuthGroups, a.AuthPolicy)
	patSvc := newPATService(a, cfg)

	// One Committer for every usecase that publishes watch events, so that all
	// of them publish in commit order (see txevents.Committer).
	committer := txevents.NewCommitter(a.StorageManager)

	services := &Services{
		Config: configuc.New(
			a.StorageManager,
			committer,
			pdp,
			a.ConfigRepo,
			a.LeaseRepo,
			a.Watch,
			a.NamespaceRepo,
			schemaValidator,
		),
		Namespace: nsuc.New(a.StorageManager, pdp, a.NamespaceRepo, a.ConfigRepo, a.Watch),
		Schema:    schemauc.New(pdp, a.SchemaRepo, a.NamespaceRepo),
		Clients:   clientsuc.New(pdp, a.ClientRegistry, a.ClientHistory),
		Dashboard: dashboarduc.New(
			pdp,
			a.NamespaceRepo,
			a.ConfigRepo,
			a.ConfigRepo,
			a.ClientRegistry,
		),
		Transfer: transferuc.New(pdp, a.ConfigRepo, a.NamespaceRepo),
		Webhook:  webhookuc.New(pdp, a.WebhookRepo, a.WebhookDispatcher),
		Profile:  profileuc.New(a.StorageManager, pdp, a.AuthUsers, a.AuthUsers, sessionSvc),
		User: useruc.New(
			a.StorageManager,
			a.AuthUsers,
			userSvc,
			a.AuthGroups,
			sessionSvc,
			patSvc,
			pdp,
			pap,
			scope,
		),
		Group:    groupuc.New(a.StorageManager, a.AuthGroups, pdp, pap, scope),
		Token:    tokenuc.New(a.StorageManager, pdp, a.AuthTokens),
		PAT:      patuc.New(a.StorageManager, patSvc, a.AuthUsers, scope),
		Session:  sessionuc.New(a.StorageManager, sessionSvc, scope, pdp),
		EtcdAuth: etcdauthuc.New(a.StorageManager, a.AuthUsers, a.AuthGroups, pap),
		Filter:   filteruc.New(pdp, a.NamespaceRepo, a.AuthGroups, a.AuthUsers),
		// Background workers; started by cmd/service/main.go.
		HistoryPruner:       newHistoryPruner(a, cfg),
		AuthRetentionPurger: newAuthRetentionPurger(a, cfg),

		Authz:          authzSvc,
		PATPermissions: authz.NewPDP(enforcer),
		AdminBootstrap: adminBootstrap,
	}

	// Assigned after the literal rather than inside it: revoking a lease deletes
	// the keys it held, and that goes through the config usecase so the deletion
	// keeps its revision and watch semantics (see usecase/lease.keyDeleter).
	services.Lease = newLeaseService(a, cfg, committer, services.Config)
	services.LeaseExpirer = leaseuc.NewExpirer(
		services.Lease,
		cfg.Lease.SweepInterval,
		cfg.Lease.SweepBatch,
	)

	if err := configureAuthService(ctx, services, a, cfg, userSvc, sessionSvc); err != nil {
		return nil, err
	}

	return services, nil
}

// newPATService builds the personal access token service with the configured
// lifetimes.
func newPATService(a *Adapters, cfg config.Config) *pats.Service {
	return pats.New(a.PATRepo, a.PATEventRepo, pats.RealClock{}, pats.Limits{
		DefaultTTL: cfg.Client.Auth.PAT.DefaultTTL,
		MaxTTL:     cfg.Client.Auth.PAT.MaxTTL,
	})
}

// newLeaseService builds the lease usecase. keys is the config usecase, and
// committer the one it was built with: a revoke's key deletions publish from
// the revoke's transaction, in the same commit order as every other write.
func newLeaseService(
	a *Adapters,
	cfg config.Config,
	committer *txevents.Committer,
	keys *configuc.Service,
) *leaseuc.Service {
	return leaseuc.New(a.StorageManager, committer, a.LeaseRepo, keys, leaseuc.Config{
		MinTTL:              cfg.Lease.MinTTL,
		MaxTTL:              cfg.Lease.MaxTTL,
		CheckpointThreshold: cfg.Lease.CheckpointThreshold,
	})
}

// newHistoryPruner builds the worker applying the configured retention window.
func newHistoryPruner(a *Adapters, cfg config.Config) *retentionuc.Pruner {
	return retentionuc.NewPruner(
		retentionuc.New(a.StorageManager, a.ConfigRepo),
		cfg.History.RetainRevisions,
		cfg.History.PruneInterval,
		cfg.History.PruneBatch,
	)
}

// newAuthRetentionPurger builds the worker deleting ended sessions and old auth
// events.
func newAuthRetentionPurger(a *Adapters, cfg config.Config) *authretentionuc.Purger {
	return authretentionuc.NewPurger(
		authretentionuc.New(a.StorageManager, a.SessionRepo, a.SessionEventRepo, a.PATEventRepo),
		authretentionuc.Config{
			SessionGrace:   cfg.AuthRetention.Sessions,
			EventRetention: cfg.AuthRetention.Events,
			Interval:       cfg.AuthRetention.Interval,
			Batch:          cfg.AuthRetention.Batch,
		},
	)
}

// configureAuthService wires the auth usecase (and its OIDC provider, when
// configured) onto services when UI auth is enabled. Split out of NewServices
// to keep the constructor focused on plain dependency wiring.
func configureAuthService(
	ctx context.Context,
	services *Services,
	a *Adapters,
	cfg config.Config,
	userSvc *auth.UserService,
	sessionSvc *sessions.Service,
) error {
	if !cfg.UI.Auth.Enabled || cfg.UI.Auth.Type == domain.AuthTypeNone {
		return nil
	}

	var oidcProvider *auth.OIDCProvider

	if cfg.UI.Auth.Type == domain.AuthTypeOIDC {
		provider, err := auth.NewOIDCProvider(ctx, auth.OIDCConfig{
			IssuerURL:    cfg.UI.Auth.OIDC.IssuerURL,
			ClientID:     cfg.UI.Auth.OIDC.ClientID,
			ClientSecret: cfg.UI.Auth.OIDC.ClientSecret,
			RedirectURL:  cfg.UI.Auth.OIDC.RedirectURL,
			Scopes:       cfg.UI.Auth.OIDC.Scopes,
		})
		if err != nil {
			return fmt.Errorf("create oidc provider: %w", err)
		}

		oidcProvider = provider
	}

	services.Auth = authuc.New(
		a.StorageManager,
		oidcProvider,
		userSvc,
		sessionSvc,
	)
	services.CLILogin = cliloginuc.New(a.StorageManager, clicode.New(time.Now), a.AuthUsers, sessionSvc)

	return nil
}
