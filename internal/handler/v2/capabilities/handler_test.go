package capabilities_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sergeyslonimsky/elara/internal/handler/v2/capabilities"
	capabilitiesv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/capabilities/v1"
)

func TestHandler_GetCapabilities(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                  string
		etcdTokenAuthEnabled  bool
		userManagementEnabled bool
		demoMode              bool
		opts                  []capabilities.Option
		want                  *capabilitiesv1.GetCapabilitiesResponse
	}{
		{
			name:                  "both enabled",
			etcdTokenAuthEnabled:  true,
			userManagementEnabled: true,
			want: &capabilitiesv1.GetCapabilitiesResponse{
				EtcdTokenAuthEnabled:  true,
				UserManagementEnabled: true,
			},
		},
		{
			name:                 "etcd token auth enabled, user management disabled",
			etcdTokenAuthEnabled: true,
			want:                 &capabilitiesv1.GetCapabilitiesResponse{EtcdTokenAuthEnabled: true},
		},
		{
			name:                  "etcd token auth disabled, user management enabled",
			userManagementEnabled: true,
			want:                  &capabilitiesv1.GetCapabilitiesResponse{UserManagementEnabled: true},
		},
		{
			name: "both disabled",
			want: &capabilitiesv1.GetCapabilitiesResponse{},
		},
		{
			name:                  "demo mode enabled",
			userManagementEnabled: true,
			demoMode:              true,
			want: &capabilitiesv1.GetCapabilitiesResponse{
				UserManagementEnabled: true,
				DemoMode:              true,
			},
		},
		{
			name:                  "pats reported with their expiry limits when the option is given",
			etcdTokenAuthEnabled:  true,
			userManagementEnabled: true,
			opts: []capabilities.Option{capabilities.WithPATs(capabilities.PATCapability{
				DefaultTTL: 48 * time.Hour,
				MaxTTL:     90 * 24 * time.Hour,
			})},
			want: &capabilitiesv1.GetCapabilitiesResponse{
				EtcdTokenAuthEnabled:  true,
				UserManagementEnabled: true,
				PatsEnabled:           true,
				PatDefaultTtl:         durationpb.New(48 * time.Hour),
				PatMaxTtl:             durationpb.New(90 * 24 * time.Hour),
			},
		},
		{
			name:                  "pats not reported without the option even when auth is enabled",
			etcdTokenAuthEnabled:  true,
			userManagementEnabled: true,
			opts:                  nil,
			want: &capabilitiesv1.GetCapabilitiesResponse{
				EtcdTokenAuthEnabled:  true,
				UserManagementEnabled: true,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := capabilities.New(tc.etcdTokenAuthEnabled, tc.userManagementEnabled, tc.demoMode, tc.opts...)

			resp, err := h.GetCapabilities(
				t.Context(),
				connect.NewRequest(&capabilitiesv1.GetCapabilitiesRequest{}),
			)

			require.NoError(t, err)
			assert.True(t, proto.Equal(tc.want, resp.Msg), "got %v, want %v", resp.Msg, tc.want)
		})
	}
}
