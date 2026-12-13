package session

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sergeyslonimsky/elara/internal/domain"
	sessionv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/session/v1"
)

// toProto converts a session for the API. The ID is replaced by the handle:
// the ID is the session's bearer credential.
func toProto(s *domain.Session, now time.Time) *sessionv1.Session {
	out := &sessionv1.Session{
		Handle:     s.Handle(),
		UserId:     s.UserID,
		ClientType: clientTypeToProto(s.ClientType),
		Status:     statusToProto(s.Status(now)),
		Ip:         s.IP,
		UserAgent:  s.UserAgent,
		CreatedAt:  timestamppb.New(s.CreatedAt),
		LastSeenAt: timestamppb.New(s.LastSeenAt),
		ExpiresAt:  timestamppb.New(s.ExpiresAt),
		RevokedBy:  s.RevokedBy,
	}

	if s.RevokedAt != nil {
		out.RevokedAt = timestamppb.New(*s.RevokedAt)
	}

	return out
}

// eventToProto converts an audit event for the API, with the session's
// handle in place of its ID.
func eventToProto(e *domain.SessionEvent) *sessionv1.SessionEvent {
	return &sessionv1.SessionEvent{
		Id:            e.ID,
		SessionHandle: domain.SessionHandle(e.SessionID),
		UserId:        e.UserID,
		Type:          eventTypeToProto(e.Type),
		Reason:        e.Reason,
		Ip:            e.IP,
		UserAgent:     e.UserAgent,
		Timestamp:     timestamppb.New(e.Timestamp),
	}
}

func clientTypeToProto(t domain.ClientType) sessionv1.ClientType {
	switch t {
	case domain.ClientTypeWeb:
		return sessionv1.ClientType_CLIENT_TYPE_WEB
	case domain.ClientTypeCLI:
		return sessionv1.ClientType_CLIENT_TYPE_CLI
	default:
		return sessionv1.ClientType_CLIENT_TYPE_UNSPECIFIED
	}
}

func statusToProto(s domain.SessionStatus) sessionv1.SessionStatus {
	switch s {
	case domain.SessionStatusActive:
		return sessionv1.SessionStatus_SESSION_STATUS_ACTIVE
	case domain.SessionStatusRevoked:
		return sessionv1.SessionStatus_SESSION_STATUS_REVOKED
	case domain.SessionStatusExpired:
		return sessionv1.SessionStatus_SESSION_STATUS_EXPIRED
	default:
		return sessionv1.SessionStatus_SESSION_STATUS_UNSPECIFIED
	}
}

func eventTypeToProto(t domain.SessionEventType) sessionv1.SessionEventType {
	switch t {
	case domain.SessionEventCreated:
		return sessionv1.SessionEventType_SESSION_EVENT_TYPE_CREATED
	case domain.SessionEventRefreshed:
		return sessionv1.SessionEventType_SESSION_EVENT_TYPE_REFRESHED
	case domain.SessionEventRevokedByUser:
		return sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_BY_USER
	case domain.SessionEventRevokedByAdmin:
		return sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_BY_ADMIN
	case domain.SessionEventRevokedCascade:
		return sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_CASCADE
	default:
		return sessionv1.SessionEventType_SESSION_EVENT_TYPE_UNSPECIFIED
	}
}

// eventTypeFromProto maps a filter type; unspecified means no type filter.
func eventTypeFromProto(t sessionv1.SessionEventType) domain.SessionEventType {
	switch t {
	case sessionv1.SessionEventType_SESSION_EVENT_TYPE_CREATED:
		return domain.SessionEventCreated
	case sessionv1.SessionEventType_SESSION_EVENT_TYPE_REFRESHED:
		return domain.SessionEventRefreshed
	case sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_BY_USER:
		return domain.SessionEventRevokedByUser
	case sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_BY_ADMIN:
		return domain.SessionEventRevokedByAdmin
	case sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_CASCADE:
		return domain.SessionEventRevokedCascade
	case sessionv1.SessionEventType_SESSION_EVENT_TYPE_UNSPECIFIED:
		return ""
	default:
		return ""
	}
}
