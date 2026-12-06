package authctx

import "github.com/sergeyslonimsky/elara/internal/domain"

// PrincipalKind names the credential a Principal authenticated with.
type PrincipalKind string

const (
	// PrincipalServiceToken is a service Token (domain.Token): a 3rd-party
	// service credential whose rights are its own Scope.
	PrincipalServiceToken PrincipalKind = "service_token"
	// PrincipalBypass is the local admin the etcd interceptor substitutes when
	// permission checks are skipped and the request carries no usable token.
	PrincipalBypass PrincipalKind = "bypass"
)

// Scope is what a Principal may touch: the namespaces it is confined to ("*"
// for all of them) and the role it acts with there.
type Scope struct {
	Namespaces []string
	Role       domain.Role
}

// Principal is the caller of the etcd-compatible gRPC API, as authenticated by
// its interceptor (the service-credential path). The user/session path used by
// the UI and ConnectRPC uses WithSession / UserFromContext instead.
type Principal struct {
	Kind PrincipalKind
	// Name is the display name of the credential.
	Name string
	// IssuedBy is the email of the user who issued the credential. It exists
	// for audit attribution only and is never an authorization subject: a
	// service token's rights are its own Scope, not its issuer's.
	IssuedBy string
	Scope    Scope
}
