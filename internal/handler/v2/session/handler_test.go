package session_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/session"
	session_mock "github.com/sergeyslonimsky/elara/internal/handler/v2/session/mocks"
	commonv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/common/v1"
	sessionv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/session/v1"
	sessionuc "github.com/sergeyslonimsky/elara/internal/usecase/session"
)

const (
	rawIDPrefix = "raw-session-secret-"
	currentID   = rawIDPrefix + "current"
	otherID     = rawIDPrefix + "other"
	targetID    = "00000000-0000-0000-0000-00000000000c"
)

var (
	ownerUUID  = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	ownerActor = domain.AuthInfo{UserID: ownerUUID.String(), Email: "owner@example.com", Name: "Owner"}

	// The handler derives status from the wall clock, so lifetimes sit far
	// in the past or the future.
	created  = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	lastSeen = created.Add(time.Hour)
	expires  = time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	expired  = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	revoked  = created.Add(2 * time.Hour)

	errUnauthenticated = connect.NewError(connect.CodeUnauthenticated, domain.ErrUnauthorized)
)

type mocks struct {
	authz *session_mock.Mockauthz
	uc    *session_mock.Mockusecase
}

// withOwner authenticates ctx as the owner on the session currentID.
func withOwner(ctx context.Context) context.Context {
	return authctx.WithSession(ctx, &domain.Session{ID: currentID, UserID: ownerUUID.String()}, &domain.User{
		ID:          ownerUUID,
		Email:       "owner@example.com",
		DisplayName: "Owner",
	})
}

func domainSession(id string, opts ...func(*domain.Session)) *domain.Session {
	s := &domain.Session{
		ID:         id,
		UserID:     ownerUUID.String(),
		ClientType: domain.ClientTypeWeb,
		IP:         "10.0.0.1",
		UserAgent:  "firefox",
		CreatedAt:  created,
		LastSeenAt: lastSeen,
		ExpiresAt:  expires,
	}

	for _, o := range opts {
		o(s)
	}

	return s
}

func protoSession(id string, opts ...func(*sessionv1.Session)) *sessionv1.Session {
	s := &sessionv1.Session{
		Handle:     domain.SessionHandle(id),
		UserId:     ownerUUID.String(),
		ClientType: sessionv1.ClientType_CLIENT_TYPE_WEB,
		Status:     sessionv1.SessionStatus_SESSION_STATUS_ACTIVE,
		Ip:         "10.0.0.1",
		UserAgent:  "firefox",
		CreatedAt:  timestamppb.New(created),
		LastSeenAt: timestamppb.New(lastSeen),
		ExpiresAt:  timestamppb.New(expires),
	}

	for _, o := range opts {
		o(s)
	}

	return s
}

// runCase is the shared test body: build the handler, call the RPC, check
// the connect code or the response, and that no raw session ID leaked.
func runCase(
	t *testing.T,
	mockFunc func(ctx context.Context, m mocks) context.Context,
	call func(ctx context.Context, h *session.Handler) (proto.Message, error),
	wantCode connect.Code,
	want proto.Message,
) {
	t.Helper()

	ctrl := gomock.NewController(t)
	m := mocks{authz: session_mock.NewMockauthz(ctrl), uc: session_mock.NewMockusecase(ctrl)}
	ctx := mockFunc(t.Context(), m)

	got, err := call(ctx, session.New(m.authz, m.uc))

	if wantCode != 0 {
		require.Error(t, err)
		assert.Equal(t, wantCode, connect.CodeOf(err))

		return
	}

	require.NoError(t, err)
	assert.True(t, proto.Equal(want, got), "got %v, want %v", got, want)

	// Every raw session ID in these tests starts with rawIDPrefix; no field of
	// any response may carry one.
	assert.NotContains(t, prototext.Format(got), rawIDPrefix, "raw session id must never leave the server")
}

func TestHandler_ListMySessions(t *testing.T) {
	t.Parallel()

	call := func(ctx context.Context, h *session.Handler) (proto.Message, error) {
		resp, err := h.ListMySessions(ctx, connect.NewRequest(&sessionv1.ListMySessionsRequest{}))
		if err != nil {
			return nil, err
		}

		return resp.Msg, nil
	}

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
		want     *sessionv1.ListMySessionsResponse
	}{
		{
			name: "marks only the request's session current and carries handles",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListMine(ctx, ownerActor).Return([]*domain.Session{
					domainSession(otherID, func(s *domain.Session) { s.ClientType = domain.ClientTypeCLI }),
					domainSession(currentID),
				}, nil)

				return ctx
			},
			want: &sessionv1.ListMySessionsResponse{Sessions: []*sessionv1.Session{
				protoSession(
					otherID,
					func(s *sessionv1.Session) { s.ClientType = sessionv1.ClientType_CLIENT_TYPE_CLI },
				),
				protoSession(currentID, func(s *sessionv1.Session) { s.Current = true }),
			}},
		},
		{
			name: "empty list",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListMine(ctx, ownerActor).Return([]*domain.Session{}, nil)

				return ctx
			},
			want: &sessionv1.ListMySessionsResponse{Sessions: []*sessionv1.Session{}},
		},
		{
			name: "unauthenticated never reaches the usecase",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "usecase failure maps to internal",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListMine(ctx, ownerActor).Return(nil, errors.New("db down"))

				return ctx
			},
			wantCode: connect.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runCase(t, tt.mockFunc, call, tt.wantCode, tt.want)
		})
	}
}

func TestHandler_RevokeMySession(t *testing.T) {
	t.Parallel()

	handle := domain.SessionHandle(otherID)

	call := func(ctx context.Context, h *session.Handler) (proto.Message, error) {
		resp, err := h.RevokeMySession(ctx, connect.NewRequest(&sessionv1.RevokeMySessionRequest{Handle: handle}))
		if err != nil {
			return nil, err
		}

		return resp.Msg, nil
	}

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
	}{
		{
			name: "revokes by handle",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeMine(ctx, ownerActor, handle).Return(nil)

				return ctx
			},
		},
		{
			name: "unknown handle maps to not found",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeMine(ctx, ownerActor, handle).Return(domain.ErrNotFound)

				return ctx
			},
			wantCode: connect.CodeNotFound,
		},
		{
			name: "unauthenticated never reaches the usecase",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runCase(t, tt.mockFunc, call, tt.wantCode, &sessionv1.RevokeMySessionResponse{})
		})
	}
}

func TestHandler_RevokeMyOtherSessions(t *testing.T) {
	t.Parallel()

	call := func(ctx context.Context, h *session.Handler) (proto.Message, error) {
		resp, err := h.RevokeMyOtherSessions(ctx, connect.NewRequest(&sessionv1.RevokeMyOtherSessionsRequest{}))
		if err != nil {
			return nil, err
		}

		return resp.Msg, nil
	}

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
		want     *sessionv1.RevokeMyOtherSessionsResponse
	}{
		{
			name: "keeps the request's session and reports the count",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeMyOthers(ctx, ownerActor, currentID).Return(3, nil)

				return ctx
			},
			want: &sessionv1.RevokeMyOtherSessionsResponse{RevokedCount: 3},
		},
		{
			name: "unauthenticated never reaches the usecase",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "usecase failure maps to internal",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeMyOthers(ctx, ownerActor, currentID).Return(0, errors.New("db down"))

				return ctx
			},
			wantCode: connect.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runCase(t, tt.mockFunc, call, tt.wantCode, tt.want)
		})
	}
}

func TestHandler_ListUserSessions(t *testing.T) {
	t.Parallel()

	call := func(ctx context.Context, h *session.Handler) (proto.Message, error) {
		resp, err := h.ListUserSessions(ctx, connect.NewRequest(&sessionv1.ListUserSessionsRequest{UserId: targetID}))
		if err != nil {
			return nil, err
		}

		return resp.Msg, nil
	}

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
		want     *sessionv1.ListUserSessionsResponse
	}{
		{
			name: "maps active, expired and revoked status, none current",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListForUser(ctx, ownerActor, targetID).Return([]*domain.Session{
					domainSession(currentID),
					domainSession(rawIDPrefix+"expired", func(s *domain.Session) { s.ExpiresAt = expired }),
					domainSession(rawIDPrefix+"revoked", func(s *domain.Session) {
						s.RevokedAt = &revoked
						s.RevokedBy = "admin-id"
					}),
				}, nil)

				return ctx
			},
			want: &sessionv1.ListUserSessionsResponse{Sessions: []*sessionv1.Session{
				protoSession(currentID),
				protoSession(rawIDPrefix+"expired", func(s *sessionv1.Session) {
					s.ExpiresAt = timestamppb.New(expired)
					s.Status = sessionv1.SessionStatus_SESSION_STATUS_EXPIRED
				}),
				protoSession(rawIDPrefix+"revoked", func(s *sessionv1.Session) {
					s.Status = sessionv1.SessionStatus_SESSION_STATUS_REVOKED
					s.RevokedAt = timestamppb.New(revoked)
					s.RevokedBy = "admin-id"
				}),
			}},
		},
		{
			name: "unauthenticated never reaches the usecase",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "forbidden maps to permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListForUser(ctx, ownerActor, targetID).Return(nil, domain.ErrForbidden)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "anti-escalation maps to permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListForUser(ctx, ownerActor, targetID).Return(nil, domain.ErrPermissionEscalation)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runCase(t, tt.mockFunc, call, tt.wantCode, tt.want)
		})
	}
}

func TestHandler_TerminateSession(t *testing.T) {
	t.Parallel()

	handle := domain.SessionHandle(otherID)
	in := sessionuc.TerminateInput{UserID: targetID, Handle: handle, Reason: "suspicious login"}

	call := func(ctx context.Context, h *session.Handler) (proto.Message, error) {
		resp, err := h.TerminateSession(ctx, connect.NewRequest(&sessionv1.TerminateSessionRequest{
			UserId: targetID,
			Handle: handle,
			Reason: "suspicious login",
		}))
		if err != nil {
			return nil, err
		}

		return resp.Msg, nil
	}

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
	}{
		{
			name: "maps user, handle and reason",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().Terminate(ctx, ownerActor, in).Return(nil)

				return ctx
			},
		},
		{
			name: "unauthenticated never reaches the usecase",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "forbidden maps to permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().Terminate(ctx, ownerActor, in).Return(domain.ErrForbidden)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "anti-escalation maps to permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().Terminate(ctx, ownerActor, in).Return(domain.ErrPermissionEscalation)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "unknown handle maps to not found",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().Terminate(ctx, ownerActor, in).Return(domain.ErrNotFound)

				return ctx
			},
			wantCode: connect.CodeNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runCase(t, tt.mockFunc, call, tt.wantCode, &sessionv1.TerminateSessionResponse{})
		})
	}
}

func TestHandler_ListSessionEvents(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)

	call := func(req *sessionv1.ListSessionEventsRequest) func(context.Context, *session.Handler) (proto.Message, error) {
		return func(ctx context.Context, h *session.Handler) (proto.Message, error) {
			resp, err := h.ListSessionEvents(ctx, connect.NewRequest(req))
			if err != nil {
				return nil, err
			}

			return resp.Msg, nil
		}
	}

	fullReq := &sessionv1.ListSessionEventsRequest{
		UserId:     targetID,
		Type:       sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_BY_ADMIN,
		From:       timestamppb.New(from),
		To:         timestamppb.New(to),
		Pagination: &commonv1.PaginationRequest{Limit: 10, Offset: 20},
	}
	fullIn := sessionuc.ListEventsInput{
		Limit:  10,
		Offset: 20,
		UserID: targetID,
		Type:   domain.SessionEventRevokedByAdmin,
		From:   from,
		To:     to,
	}

	tests := []struct {
		name     string
		req      *sessionv1.ListSessionEventsRequest
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
		want     *sessionv1.ListSessionEventsResponse
	}{
		{
			name: "maps the filter and the page, events carry handles",
			req:  fullReq,
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListEvents(ctx, ownerActor, fullIn).Return(&domain.Page[*domain.SessionEvent]{
					Items: []*domain.SessionEvent{{
						ID:        "ev-1",
						SessionID: otherID,
						UserID:    targetID,
						Type:      domain.SessionEventRevokedByAdmin,
						Reason:    "suspicious login",
						IP:        "10.0.0.1",
						UserAgent: "firefox",
						Timestamp: created,
					}},
					Total:  31,
					Limit:  10,
					Offset: 20,
				}, nil)

				return ctx
			},
			want: &sessionv1.ListSessionEventsResponse{
				Events: []*sessionv1.SessionEvent{{
					Id:            "ev-1",
					SessionHandle: domain.SessionHandle(otherID),
					UserId:        targetID,
					Type:          sessionv1.SessionEventType_SESSION_EVENT_TYPE_REVOKED_BY_ADMIN,
					Reason:        "suspicious login",
					Ip:            "10.0.0.1",
					UserAgent:     "firefox",
					Timestamp:     timestamppb.New(created),
				}},
				Pagination: &commonv1.PaginationResponse{Total: 31, Limit: 10, Offset: 20},
			},
		},
		{
			name: "empty request means no filter",
			req:  &sessionv1.ListSessionEventsRequest{},
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListEvents(ctx, ownerActor, sessionuc.ListEventsInput{}).
					Return(&domain.Page[*domain.SessionEvent]{Items: []*domain.SessionEvent{}, Limit: 20}, nil)

				return ctx
			},
			want: &sessionv1.ListSessionEventsResponse{
				Events:     []*sessionv1.SessionEvent{},
				Pagination: &commonv1.PaginationResponse{Limit: 20},
			},
		},
		{
			name: "negative limit is rejected before the usecase",
			req:  &sessionv1.ListSessionEventsRequest{Pagination: &commonv1.PaginationRequest{Limit: -1}},
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)

				return ctx
			},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name: "unauthenticated never reaches the usecase",
			req:  fullReq,
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "forbidden maps to permission denied",
			req:  fullReq,
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListEvents(ctx, ownerActor, fullIn).Return(nil, domain.ErrForbidden)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "anti-escalation maps to permission denied",
			req:  fullReq,
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListEvents(ctx, ownerActor, fullIn).Return(nil, domain.ErrPermissionEscalation)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "validation error maps to invalid argument",
			req:  fullReq,
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListEvents(ctx, ownerActor, fullIn).
					Return(nil, domain.NewValidationError("to", "to must be after from"))

				return ctx
			},
			wantCode: connect.CodeInvalidArgument,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runCase(t, tt.mockFunc, call(tt.req), tt.wantCode, tt.want)
		})
	}
}
