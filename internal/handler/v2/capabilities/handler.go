package capabilities

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	capabilitiesv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/capabilities/v1"
)

// Handler implements capabilitiesv1connect.CapabilitiesServiceHandler.
type Handler struct {
	etcdTokenAuthEnabled  bool
	userManagementEnabled bool
	demoMode              bool
	pats                  *PATCapability
}

// PATCapability describes personal access tokens when PATService is mounted.
type PATCapability struct {
	DefaultTTL time.Duration
	MaxTTL     time.Duration
}

// Option configures optional capabilities.
type Option func(*Handler)

// WithPATs reports personal access tokens as available with the given expiry
// limits. Pass it exactly when PATService is mounted.
func WithPATs(pat PATCapability) Option {
	return func(h *Handler) {
		h.pats = &pat
	}
}

// New returns a new Handler wired with the conditionally-mounted feature flags.
func New(etcdTokenAuthEnabled, userManagementEnabled, demoMode bool, opts ...Option) *Handler {
	h := &Handler{
		etcdTokenAuthEnabled:  etcdTokenAuthEnabled,
		userManagementEnabled: userManagementEnabled,
		demoMode:              demoMode,
	}

	for _, opt := range opts {
		opt(h)
	}

	return h
}

func (h *Handler) GetCapabilities(
	_ context.Context,
	_ *connect.Request[capabilitiesv1.GetCapabilitiesRequest],
) (*connect.Response[capabilitiesv1.GetCapabilitiesResponse], error) {
	resp := &capabilitiesv1.GetCapabilitiesResponse{
		EtcdTokenAuthEnabled:  h.etcdTokenAuthEnabled,
		UserManagementEnabled: h.userManagementEnabled,
		DemoMode:              h.demoMode,
	}

	if h.pats != nil {
		resp.PatsEnabled = true
		resp.PatDefaultTtl = durationpb.New(h.pats.DefaultTTL)
		resp.PatMaxTtl = durationpb.New(h.pats.MaxTTL)
	}

	return connect.NewResponse(resp), nil
}
