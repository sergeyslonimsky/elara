package service

import (
	"context"
	"net/http"
	"slices"

	"connectrpc.com/connect"
	"connectrpc.com/validate"
	"github.com/google/uuid"

	"github.com/sergeyslonimsky/elara/internal/di/config"
	"github.com/sergeyslonimsky/elara/internal/domain"
	authhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/auth"
	capabilitieshandler "github.com/sergeyslonimsky/elara/internal/handler/v2/capabilities"
	clientshandler "github.com/sergeyslonimsky/elara/internal/handler/v2/clients"
	confighandler "github.com/sergeyslonimsky/elara/internal/handler/v2/config"
	dashboardhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/dashboard"
	filterhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/filter"
	grouphandler "github.com/sergeyslonimsky/elara/internal/handler/v2/group"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/interceptor"
	namespacehandler "github.com/sergeyslonimsky/elara/internal/handler/v2/namespace"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/origin"
	pathandler "github.com/sergeyslonimsky/elara/internal/handler/v2/pat"
	profilehandler "github.com/sergeyslonimsky/elara/internal/handler/v2/profile"
	sessionhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/session"
	tokenhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/token"
	transferhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/transfer"
	userhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/user"
	webhookhandler "github.com/sergeyslonimsky/elara/internal/handler/v2/webhook"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/auth/v1/authv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/capabilities/v1/capabilitiesv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/clients/v1/clientsv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/config/v1/configv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/dashboard/v1/dashboardv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/filter/v1/filterv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/group/v1/groupv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/namespace/v1/namespacev1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/pat/v1/patv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/profile/v1/profilev1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/session/v1/sessionv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/token/v1/tokenv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/transfer/v1/transferv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/user/v1/userv1connect"
	"github.com/sergeyslonimsky/elara/internal/proto/elara/webhook/v1/webhookv1connect"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
)

type V2Handlers struct {
	Config       *confighandler.ConfigHandler
	Schema       *confighandler.SchemaHandler
	Namespace    *namespacehandler.Handler
	Clients      *clientshandler.Handler
	Dashboard    *dashboardhandler.Handler
	Transfer     *transferhandler.Handler
	Webhook      *webhookhandler.Handler
	Filter       *filterhandler.Handler
	Auth         *authhandler.Handler
	Profile      *profilehandler.Handler
	Users        *userhandler.Handler
	Groups       *grouphandler.Handler
	Tokens       *tokenhandler.Handler
	PATs         *pathandler.Handler
	Sessions     *sessionhandler.Handler
	Capabilities capabilitiesv1connect.CapabilitiesServiceHandler
}

func NewV2Handlers(s *Services, _ *sessions.Service, cfg config.Config) *V2Handlers {
	handlers := &V2Handlers{}

	initCoreHandlers(handlers, s)
	initAuthHandlers(handlers, s, cfg)
	initIAMHandlers(handlers, s, cfg)

	return handlers
}

func initCoreHandlers(handlers *V2Handlers, s *Services) {
	handlers.Config = confighandler.NewConfigHandler(s.Authz, s.Config)
	handlers.Schema = confighandler.NewSchemaHandler(s.Authz, s.Schema)
	handlers.Namespace = namespacehandler.New(s.Authz, s.Namespace)
	handlers.Clients = clientshandler.NewHandler(s.Authz, s.Clients)
	handlers.Dashboard = dashboardhandler.New(s.Dashboard)
	handlers.Transfer = transferhandler.New(s.Authz, s.Transfer)
	handlers.Webhook = webhookhandler.New(s.Authz, s.Webhook)
	handlers.Filter = filterhandler.New(s.Filter)
}

func initAuthHandlers(handlers *V2Handlers, s *Services, cfg config.Config) {
	var (
		authOpts    []authhandler.Option
		profileOpts []profilehandler.Option
	)

	if s.CLILogin != nil {
		authOpts = append(authOpts, authhandler.WithCLILogin(s.CLILogin))
		profileOpts = append(profileOpts, profilehandler.WithCLILogin(s.CLILogin))
	}

	handlers.Auth = authhandler.NewHandler(
		s.Auth,
		cfg.UI.Auth.Type,
		cfg.UI.Auth.Session.SecureCookie,
		authOpts...,
	)
	handlers.Profile = profilehandler.New(
		s.Profile,
		cfg.UI.Auth.Type,
		cfg.UI.Auth.Session.SecureCookie,
		profileOpts...,
	)

	if cfg.Client.Auth.Enabled {
		handlers.Tokens = tokenhandler.New(s.Authz, s.Token)
	}

	var capabilityOpts []capabilitieshandler.Option

	// A PAT belongs to a user and is used on the etcd port, so it needs both
	// real UI auth (there are users; passthrough has none) and etcd client
	// auth (it can be presented). Capabilities report the same decision, so
	// the UI never re-derives it.
	if patsEnabled(cfg) {
		handlers.PATs = pathandler.New(s.Authz, s.PAT)
		capabilityOpts = append(capabilityOpts, capabilitieshandler.WithPATs(capabilitieshandler.PATCapability{
			DefaultTTL: cfg.Client.Auth.PAT.DefaultTTL,
			MaxTTL:     cfg.Client.Auth.PAT.MaxTTL,
		}))
	}

	handlers.Capabilities = capabilitieshandler.New(
		cfg.Client.Auth.Enabled,
		cfg.UI.Auth.Enabled,
		cfg.Demo.Enabled,
		capabilityOpts...,
	)
}

// patsEnabled reports whether users can issue personal access tokens.
func patsEnabled(cfg config.Config) bool {
	return cfg.Client.Auth.Enabled && cfg.UI.Auth.Enabled && cfg.UI.Auth.Type != domain.AuthTypeNone
}

func initIAMHandlers(handlers *V2Handlers, s *Services, cfg config.Config) {
	if !cfg.UI.Auth.Enabled {
		return
	}

	handlers.Users = userhandler.New(s.User, cfg.UI.Auth.Type)
	handlers.Groups = grouphandler.NewHandler(s.Authz, s.Group)

	// Passthrough auth has no users and therefore no sessions to manage.
	if cfg.UI.Auth.Type != domain.AuthTypeNone {
		handlers.Sessions = sessionhandler.New(s.Authz, s.Session)
	}
}

type server interface {
	Mount(pattern string, handler http.Handler)
}

// userLookup is the consumer-side interface required by the auth interceptor.
// The concrete *bbolt.UserRepo satisfies it.
type userLookup interface {
	GetByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
}

func V2Routes(
	server server,
	handlers *V2Handlers,
	sessionSvc *sessions.Service,
	users userLookup,
	cfg config.Config,
) {
	// Every ConnectRPC route, the public login endpoints included, sits behind
	// the Origin check; it only acts on unsafe requests carrying the session
	// cookie, so logging in and CLI calls are unaffected.
	server = originGuardedServer{
		server: server,
		guard:  origin.NewGuard(cfg.HTTP.CORS.AllowedOrigins),
	}

	sharedInterceptors := []connect.Interceptor{
		interceptor.NewRecoveryInterceptor(),
		interceptor.NewLoggingInterceptor(),
		validate.NewInterceptor(),
	}

	publicInterceptors := slices.Clone(sharedInterceptors)
	privateInterceptors := slices.Clone(sharedInterceptors)

	if sessionSvc != nil {
		skip := cfg.ShouldSkipPermissionsForUI()
		privateInterceptors = append(
			privateInterceptors,
			interceptor.NewAuthInterceptor(
				sessionSvc,
				users,
				interceptor.WithAuthSkipPermissions(skip),
			),
		)
	}

	publicOpts := connect.WithInterceptors(publicInterceptors...)
	privateOpts := connect.WithInterceptors(privateInterceptors...)

	// Public: auth service (login endpoints).
	path, handler := authv1connect.NewAuthServiceHandler(handlers.Auth, publicOpts)
	server.Mount(path, handler)

	// Private: all other services.
	path, handler = configv1connect.NewConfigServiceHandler(handlers.Config, privateOpts)
	server.Mount(path, handler)

	path, handler = namespacev1connect.NewNamespaceServiceHandler(handlers.Namespace, privateOpts)
	server.Mount(path, handler)

	path, handler = clientsv1connect.NewClientsServiceHandler(handlers.Clients, privateOpts)
	server.Mount(path, handler)

	path, handler = dashboardv1connect.NewDashboardServiceHandler(handlers.Dashboard, privateOpts)
	server.Mount(path, handler)

	path, handler = transferv1connect.NewTransferServiceHandler(handlers.Transfer, privateOpts)
	server.Mount(path, handler)

	path, handler = configv1connect.NewSchemaServiceHandler(handlers.Schema, privateOpts)
	server.Mount(path, handler)

	path, handler = webhookv1connect.NewWebhookServiceHandler(handlers.Webhook, privateOpts)
	server.Mount(path, handler)

	path, handler = profilev1connect.NewProfileServiceHandler(handlers.Profile, privateOpts)
	server.Mount(path, handler)

	path, handler = capabilitiesv1connect.NewCapabilitiesServiceHandler(handlers.Capabilities, privateOpts)
	server.Mount(path, handler)

	path, handler = filterv1connect.NewFilterServiceHandler(handlers.Filter, privateOpts)
	server.Mount(path, handler)

	mountIAMRoutes(server, handlers, privateOpts)
	mountCredentialRoutes(server, handlers, privateOpts)
}

// mountIAMRoutes mounts the services managing users, groups and users'
// login sessions. They are present only when UI auth is enabled.
func mountIAMRoutes(server server, handlers *V2Handlers, opts connect.HandlerOption) {
	if handlers.Users != nil {
		path, handler := userv1connect.NewUserServiceHandler(handlers.Users, opts)
		server.Mount(path, handler)
	}

	if handlers.Groups != nil {
		path, handler := groupv1connect.NewGroupServiceHandler(handlers.Groups, opts)
		server.Mount(path, handler)
	}

	if handlers.Sessions != nil {
		path, handler := sessionv1connect.NewSessionServiceHandler(handlers.Sessions, opts)
		server.Mount(path, handler)
	}
}

// mountCredentialRoutes mounts the services managing etcd-port credentials:
// service Tokens and users' personal access tokens. Each is present only when
// its configuration enables it.
func mountCredentialRoutes(server server, handlers *V2Handlers, opts connect.HandlerOption) {
	if handlers.Tokens != nil {
		path, handler := tokenv1connect.NewTokenServiceHandler(handlers.Tokens, opts)
		server.Mount(path, handler)
	}

	if handlers.PATs != nil {
		path, handler := patv1connect.NewPATServiceHandler(handlers.PATs, opts)
		server.Mount(path, handler)
	}
}

// originGuardedServer mounts every handler behind the Origin check.
type originGuardedServer struct {
	server server
	guard  *origin.Guard
}

func (s originGuardedServer) Mount(pattern string, handler http.Handler) {
	s.server.Mount(pattern, s.guard.Wrap(handler))
}
