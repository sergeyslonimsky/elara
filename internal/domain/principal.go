package domain

// PrincipalKind names how the caller of the etcd-compatible gRPC API was
// admitted. Authorization dispatches on it: each kind has its own rules and
// kinds never share them.
type PrincipalKind string

const (
	// PrincipalServiceToken is a service Token: a 3rd-party credential whose
	// rights are its own grant (Principal.Token), never its issuer's.
	PrincipalServiceToken PrincipalKind = "service_token"
	// PrincipalBypass is the local admin substituted when permission checks are
	// skipped (dangerously.skip.permissions) and the request carries no usable
	// token. Every check passes.
	PrincipalBypass PrincipalKind = "bypass"
	// PrincipalAuthDisabled is every caller when client authentication is off
	// (client.auth.enabled=false). Every check passes.
	PrincipalAuthDisabled PrincipalKind = "auth_disabled"
)

// Principal is the authenticated caller of the etcd-compatible gRPC API. The
// grant matching Kind is set; the others are nil. A user's personal access
// token gets a grant of its own here, next to Token, rather than reusing it.
//
// Build one with ServiceTokenPrincipal, BypassPrincipal or
// AuthDisabledPrincipal, which keep Kind and grant consistent.
type Principal struct {
	Kind  PrincipalKind
	Token *TokenGrant
}

// ServiceTokenPrincipal is the principal of a caller holding a service token.
func ServiceTokenPrincipal(grant TokenGrant) *Principal {
	return &Principal{Kind: PrincipalServiceToken, Token: &grant}
}

// BypassPrincipal is the principal admitted when permission checks are
// skipped and the request carries no usable token.
func BypassPrincipal() *Principal {
	return &Principal{Kind: PrincipalBypass}
}

// AuthDisabledPrincipal is the principal of every caller while client
// authentication is off.
func AuthDisabledPrincipal() *Principal {
	return &Principal{Kind: PrincipalAuthDisabled}
}

// TokenGrant is what a service token grants: the namespaces it is confined to
// ("*" for all of them) and the role it acts with there.
type TokenGrant struct {
	// TokenID identifies the credential, so that an authorizer can re-check it
	// (revoked, expired) against storage without the raw token.
	TokenID string
	// Name is the token's display name.
	Name string
	// IssuedBy is the email of the user who issued the token. It exists for
	// audit attribution only and is never an authorization subject.
	IssuedBy   string
	Namespaces []string
	Role       Role
}

// EtcdOperation names an etcd RPC that carries no key range, so it is
// authorized as a whole rather than by the keys it touches.
type EtcdOperation string

const (
	EtcdOpLeaseGrant        EtcdOperation = "lease_grant"
	EtcdOpLeaseKeepAlive    EtcdOperation = "lease_keepalive"
	EtcdOpLeaseRevoke       EtcdOperation = "lease_revoke"
	EtcdOpLeaseTimeToLive   EtcdOperation = "lease_time_to_live"
	EtcdOpLeaseList         EtcdOperation = "lease_list"
	EtcdOpCompact           EtcdOperation = "compact"
	EtcdOpMaintenanceStatus EtcdOperation = "maintenance_status"
	EtcdOpMaintenanceAlarm  EtcdOperation = "maintenance_alarm"
	EtcdOpMemberList        EtcdOperation = "member_list"
	// EtcdOpSnapshot is not served yet; it is listed so its rule exists before
	// the RPC does.
	EtcdOpSnapshot EtcdOperation = "snapshot"
)
