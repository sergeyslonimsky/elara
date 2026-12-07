package internal

import (
	"slices"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// PATMeta is the on-disk JSON shape for a domain.PAT. The primary bucket key
// is the PAT ID; `pats_by_hash` maps the secret hash to the ID and
// `pats_by_user` holds userID/patID composite keys.
type PATMeta struct {
	ID              string     `json:"id"`
	UserID          string     `json:"user_id"`
	Name            string     `json:"name"`
	SecretHash      string     `json:"secret_hash"`
	ScopeReadOnly   bool       `json:"scope_read_only,omitempty"`
	ScopeNamespaces []string   `json:"scope_namespaces,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       time.Time  `json:"expires_at"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	LastUsedIP      string     `json:"last_used_ip,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	RevokedBy       string     `json:"revoked_by,omitempty"`
}

func DomainToPATMeta(p *domain.PAT) PATMeta {
	return PATMeta{
		ID:              p.ID,
		UserID:          p.UserID,
		Name:            p.Name,
		SecretHash:      p.SecretHash,
		ScopeReadOnly:   p.Scope.ReadOnly,
		ScopeNamespaces: slices.Clone(p.Scope.Namespaces),
		CreatedAt:       p.CreatedAt,
		ExpiresAt:       p.ExpiresAt,
		LastUsedAt:      p.LastUsedAt,
		LastUsedIP:      p.LastUsedIP,
		RevokedAt:       p.RevokedAt,
		RevokedBy:       p.RevokedBy,
	}
}

func PATMetaToDomain(m PATMeta) *domain.PAT {
	return &domain.PAT{
		ID:         m.ID,
		UserID:     m.UserID,
		Name:       m.Name,
		SecretHash: m.SecretHash,
		Scope: domain.PATScope{
			ReadOnly:   m.ScopeReadOnly,
			Namespaces: slices.Clone(m.ScopeNamespaces),
		},
		CreatedAt:  m.CreatedAt,
		ExpiresAt:  m.ExpiresAt,
		LastUsedAt: m.LastUsedAt,
		LastUsedIP: m.LastUsedIP,
		RevokedAt:  m.RevokedAt,
		RevokedBy:  m.RevokedBy,
	}
}

// PATEventMeta is the on-disk JSON shape for a domain.PATEvent. The primary
// bucket key is the event ID; `pat_events_by_pat` holds patID/eventID
// composite keys.
type PATEventMeta struct {
	ID        string    `json:"id"`
	PATID     string    `json:"pat_id"`
	UserID    string    `json:"user_id"`
	Type      string    `json:"type"`
	ActorID   string    `json:"actor_id,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	IP        string    `json:"ip,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

func DomainToPATEventMeta(e *domain.PATEvent) PATEventMeta {
	return PATEventMeta{
		ID:        e.ID,
		PATID:     e.PATID,
		UserID:    e.UserID,
		Type:      string(e.Type),
		ActorID:   e.ActorID,
		Reason:    e.Reason,
		IP:        e.IP,
		Timestamp: e.Timestamp,
	}
}

func PATEventMetaToDomain(m PATEventMeta) *domain.PATEvent {
	return &domain.PATEvent{
		ID:        m.ID,
		PATID:     m.PATID,
		UserID:    m.UserID,
		Type:      domain.PATEventType(m.Type),
		ActorID:   m.ActorID,
		Reason:    m.Reason,
		IP:        m.IP,
		Timestamp: m.Timestamp,
	}
}
