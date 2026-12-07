package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/di/service"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/casbin"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Persona is an RBAC identity used in integration test cases. Membership is
// represented by Group — direct role assignments do not exist in the unified
// RBAC model (architecture.md §4: users get permissions only through groups).
type Persona struct {
	Email string
	Group string // group name, joined via g-rule (user, group:<name>, *)
}

// GroupPerm grants (object, action) in a specific domain to a group.
// Translates to Casbin p-rule: p, group:<group>, <domain>, <object>, <action>.
type GroupPerm struct {
	Group  string
	Object domain.Object
	Action domain.Action
	Domain string
}

// DefaultGroupPermissions seeds the standard test groups with permissions on
// the objects exercised by handler integration tests (namespace, config,
// transfer, user, group, token, dashboard, webhook).
var DefaultGroupPermissions = func() []GroupPerm {
	var out []GroupPerm

	// objects every "domain-scoped" group needs read or write on within its namespace(s).
	// ObjectToken is per-namespace as of EL-4 T9.6: token visibility/management
	// is gated by (Token, action, ns), not by Namespace:Read or global IAM perms.
	// Namespace is the umbrella for config/schema/transfer content; webhook and
	// token remain distinct namespace-scoped objects.
	scopedObjects := []domain.Object{
		domain.ObjectNamespace,
		domain.ObjectDashboard,
		domain.ObjectWebhook,
		domain.ObjectToken,
	}

	addGroup := func(group string, action domain.Action, namespaces ...string) {
		for _, ns := range namespaces {
			for _, obj := range scopedObjects {
				out = append(
					out,
					GroupPerm{Group: group, Object: obj, Action: action, Domain: domain.NamespaceResource(ns)},
				)
			}
		}
	}

	// devops: read+write+create in prod. (Actions are flat in the unified RBAC
	// model — Write covers update/delete on existing, Create is separate.
	// Mirror the "writer can also create and read" UX expected by fixtures.)
	addGroup("devops", domain.ActionRead, "prod")
	addGroup("devops", domain.ActionWrite, "prod")
	addGroup("devops", domain.ActionCreate, "prod")
	// developer: full r/w/c in dev, read-only in staging — mixed-permission persona.
	addGroup("developer", domain.ActionRead, "dev")
	addGroup("developer", domain.ActionWrite, "dev")
	addGroup("developer", domain.ActionCreate, "dev")
	addGroup("developer", domain.ActionRead, "staging")
	// tester: read in prod only.
	addGroup("tester", domain.ActionRead, "prod")

	// IAM objects (user, group, token) are global — tested via personas that
	// would never need cross-cutting IAM access. Superadmin handles those.

	return out
}()

// DefaultPersonas is the standard set of identities shared across all handler integration tests.
var DefaultPersonas = map[string]Persona{
	"admin":           {Email: "carol@example.com"}, // added to system:superadmin in New()
	"devops":          {Email: "alice@example.com", Group: "devops"},
	"developer":       {Email: "bob@example.com", Group: "developer"},
	"tester":          {Email: "dave@example.com", Group: "tester"},
	"no-access":       {Email: "eve@example.com"},
	"unauthenticated": {},
}

// Suite is a running httptest.Server with persona session tokens pre-issued.
type Suite struct {
	Server     *httptest.Server
	Tokens     map[string]string // persona name → raw session token
	PersonaIDs map[string]string // persona name → user UUID
	// Managers is built via the legacy service.NewManagers helper, which
	// only populates Enforcer and Sessions — Managers.Services is always
	// nil here (compiles fine, panics at runtime). Use Services below for
	// the domain-service set; do not reach through Managers.Services.
	Managers *service.Managers
	Adapters *service.Adapters
	// Services is the full domain-service set (config/namespace/schema/...),
	// built via service.NewServices — distinct from Managers.Services (see
	// its doc comment above), which is always nil on this suite.
	Services *service.Services
	// Config is the configuration the suite was built with.
	Config config.Config
}

// muxAdapter implements the server interface required by service.V2Routes.
type muxAdapter struct{ mux *http.ServeMux }

func (a *muxAdapter) Mount(pattern string, h http.Handler) { a.mux.Handle(pattern, h) }

// New starts a full Elara service manager backed by a fresh bbolt store in
// t.TempDir(). Standard seed data (prod + staging + dev namespaces with two
// configs each) and DefaultPersonas with their group memberships are wired
// before the server starts. Superadmin (`carol@example.com`) is created by
// the standard bootstrap path so no test needs to re-implement it.
func New(t *testing.T) *Suite {
	t.Helper()

	return NewWithConfig(t, func(*config.Config) {})
}

// NewWithHistoryRetention is New keeping only the newest retain revisions, for
// tests outside this package, which may not import the DI config.
func NewWithHistoryRetention(t *testing.T, retain int64) *Suite {
	t.Helper()

	return NewWithConfig(t, func(cfg *config.Config) {
		cfg.History.RetainRevisions = retain
	})
}

// NewWithConfig is New with the suite's config adjusted by configure before
// anything is built from it, so the wired services and workers follow it.
func NewWithConfig(t *testing.T, configure func(cfg *config.Config)) *Suite {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())

	cfg := testConfig(t)
	configure(&cfg)

	adapters, err := service.NewAdapters(ctx, cfg)
	require.NoError(t, err)

	managers, err := service.NewManagers(ctx, cfg, adapters)
	require.NoError(t, err)

	services, err := service.NewServices(ctx, adapters, cfg, managers.Enforcer, managers.Sessions)
	require.NoError(t, err)

	handlers := service.NewV2Handlers(services, managers.Sessions, cfg)

	t.Cleanup(func() {
		cancel()
		_ = adapters.Store.Close()
	})

	// Superadmin is created by the standard bootstrap path — same as production.
	require.NoError(t, services.AdminBootstrap.BootstrapBasic(
		ctx,
		DefaultPersonas["admin"].Email,
		"unused-password",
	))

	seedData(t, ctx, adapters)

	tokens, personaIDs := seedPersonaTokens(t, ctx, adapters, managers)

	seedRBAC(t, ctx, managers.Enforcer, adapters.StorageManager, personaIDs)

	// Bootstrap and seedRBAC write directly through the policy repo; reload
	// the enforcer cache so subsequent Enforce checks see the new rules.
	require.NoError(t, managers.Enforcer.LoadPolicy())

	mux := http.NewServeMux()
	service.V2Routes(&muxAdapter{mux}, handlers, managers.Sessions, adapters.AuthUsers, cfg)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return &Suite{
		Server:     srv,
		Tokens:     tokens,
		PersonaIDs: personaIDs,
		Managers:   managers,
		Adapters:   adapters,
		Services:   services,
		Config:     cfg,
	}
}

func testConfig(t *testing.T) config.Config {
	t.Helper()

	return config.Config{
		DataPath: t.TempDir(),
		UI: config.UI{
			Auth: config.UIAuthConfig{
				Enabled: true,
				Type:    domain.AuthTypeBasicAuth,
			},
		},
		Client: config.Client{
			History:      config.ClientHistory{MaxRecords: 1000, MaxAge: 30 * 24 * time.Hour},
			RecentEvents: config.ClientRecentEvents{Capacity: 100},
			// The production PAT lifetimes, so a PAT issued without an expiry
			// (as the profile UI does by default) gets a usable one.
			Auth: config.ClientAuth{
				PAT: config.PATConfig{DefaultTTL: 30 * 24 * time.Hour, MaxTTL: 365 * 24 * time.Hour},
			},
		},
		Metrics: config.MetricsConfig{Enabled: false},
		Tracing: config.TracingConfig{Enabled: false},
		Log:     config.LogConfig{Level: "error", Format: "text"},
		// Sweeping far more often than production, so a test that waits for a
		// lease to expire waits a fraction of a second. The threshold is zero so
		// every renewal is persisted: checkpoint throttling is worth measuring in
		// a benchmark, but in a test it only makes stored state harder to reason
		// about.
		Lease: config.Lease{
			MinTTL:              time.Second,
			SweepInterval:       20 * time.Millisecond,
			SweepBatch:          128,
			CheckpointThreshold: 0,
		},
		// No retention unless a test asks for it (NewWithConfig), as in
		// production. A pruning test waits a fraction of a second for a pass,
		// and a small batch makes every pass span several transactions.
		History: config.History{
			PruneInterval: 20 * time.Millisecond,
			PruneBatch:    4,
		},
	}
}

// seedPersonaTokens creates (or, for "admin", looks up) a domain.User per
// DefaultPersonas entry with a non-empty Email, issues a session for each,
// and returns persona name → session token / user UUID maps.
func seedPersonaTokens(
	t *testing.T,
	ctx context.Context,
	adapters *service.Adapters,
	managers *service.Managers,
) (map[string]string, map[string]string) {
	t.Helper()

	tokens := make(map[string]string, len(DefaultPersonas))
	personaIDs := make(map[string]string, len(DefaultPersonas))

	for name, p := range DefaultPersonas {
		if p.Email == "" {
			continue
		}

		var user *domain.User
		if name == "admin" {
			var err error
			user, err = adapters.AuthUsers.GetByEmail(ctx, p.Email)
			require.NoError(t, err)
		} else {
			user = &domain.User{
				ID:          uuid.New(),
				Email:       p.Email,
				DisplayName: name,
				Identities: []domain.Identity{
					{Provider: domain.ProviderBasic, Subject: p.Email},
				},
				Status: domain.UserStatusActive,
			}
			require.NoError(t, adapters.AuthUsers.Create(ctx, user))
		}
		personaIDs[name] = user.ID.String()

		sess, err := managers.Sessions.Create(ctx, sessions.CreateParams{
			UserID:     user.ID.String(),
			ClientType: string(domain.ClientTypeWeb),
		})
		require.NoError(t, err)
		tokens[name] = sess.ID
	}

	return tokens, personaIDs
}

// seedData populates the store with the standard dataset used across all integration tests.
//
// Namespaces: prod, staging, dev
// Configs: /api.json and /db.json in each namespace.
func seedData(t *testing.T, ctx context.Context, adapters *service.Adapters) {
	t.Helper()

	for _, ns := range []string{"prod", "staging", "dev"} {
		require.NoError(t, adapters.NamespaceRepo.Create(ctx, &domain.Namespace{Name: ns}))
	}

	configs := []domain.Config{
		{Path: "/api.json", Content: `{"host":"api.prod.example.com"}`, Format: domain.FormatJSON, Namespace: "prod"},
		{Path: "/db.json", Content: `{"host":"pg.prod.example.com"}`, Format: domain.FormatJSON, Namespace: "prod"},
		{
			Path:      "/api.json",
			Content:   `{"host":"api.staging.example.com"}`,
			Format:    domain.FormatJSON,
			Namespace: "staging",
		},
		{
			Path:      "/db.json",
			Content:   `{"host":"pg.staging.example.com"}`,
			Format:    domain.FormatJSON,
			Namespace: "staging",
		},
		{Path: "/api.json", Content: `{"host":"api.dev.example.com"}`, Format: domain.FormatJSON, Namespace: "dev"},
		{Path: "/db.json", Content: `{"host":"pg.dev.example.com"}`, Format: domain.FormatJSON, Namespace: "dev"},
	}

	for i := range configs {
		require.NoError(t, adapters.ConfigRepo.Create(ctx, &configs[i]))
	}
}

// AddPersona issues a session token for a fresh email and seeds the given group
// permissions on a new ad-hoc group. Use this for M9 acceptance tests that
// need finely-scoped personas (e.g. `(Group, Create, *)` only) without
// polluting DefaultGroupPermissions for everyone.
//
// Returns the raw session token to attach via itest.WithToken.
func (s *Suite) AddPersona(t *testing.T, email, group string, perms []GroupPerm) string {
	t.Helper()

	ctx := t.Context()

	user := &domain.User{
		ID:          uuid.New(),
		Email:       email,
		DisplayName: "dynamic-" + email,
		Identities: []domain.Identity{
			{Provider: domain.ProviderBasic, Subject: email},
		},
		Status: domain.UserStatusActive,
	}
	require.NoError(t, s.Adapters.AuthUsers.Create(ctx, user))

	require.NoError(
		t,
		s.Managers.Enforcer.WriteTx(
			ctx,
			s.Adapters.StorageManager,
			func(ctx context.Context, txe *casbin.TxEnforcer) error {
				for _, p := range perms {
					if err := txe.AddPolicy(
						domain.GroupResource(group),
						p.Domain,
						string(p.Object),
						string(p.Action),
					); err != nil {
						return err
					}
				}

				return txe.AddRoleForUser(user.ID.String(), domain.GroupResource(group), domain.MembershipDomain)
			},
		),
	)
	require.NoError(t, s.Managers.Enforcer.LoadPolicy())

	sess, err := s.Managers.Sessions.Create(ctx, sessions.CreateParams{
		UserID:     user.ID.String(),
		ClientType: string(domain.ClientTypeWeb),
	})
	require.NoError(t, err)

	return sess.ID
}

// seedRBAC writes DefaultGroupPermissions as Casbin p-rules and binds personas
// to their groups via g-rules. All mutations run inside a single Manager.WithTx
// so the test enforcer state matches production atomicity (architecture.md §4 L2).
func seedRBAC(
	t *testing.T,
	ctx context.Context,
	enforcer *casbin.Enforcer,
	txm storage.Manager,
	personaIDs map[string]string,
) {
	t.Helper()

	require.NoError(t, enforcer.WriteTx(ctx, txm, func(ctx context.Context, txe *casbin.TxEnforcer) error {
		for _, p := range DefaultGroupPermissions {
			if err := txe.AddPolicy(
				domain.GroupResource(p.Group),
				p.Domain,
				string(p.Object),
				string(p.Action),
			); err != nil {
				return err
			}
		}

		for name, persona := range DefaultPersonas {
			if persona.Email == "" || persona.Group == "" {
				continue
			}

			userID := personaIDs[name]
			if err := txe.AddRoleForUser(
				userID,
				domain.GroupResource(persona.Group),
				domain.MembershipDomain,
			); err != nil {
				return err
			}
		}

		return nil
	}))
}
