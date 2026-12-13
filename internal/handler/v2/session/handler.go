// Package session serves the ConnectRPC API for users' login sessions.
// Every RPC requires an authenticated session (authz.RequireAuthenticated);
// acting on another user's sessions or reading the audit log is further
// authorized by the usecase (authz.Scope.RequireManageUser, or global
// User:Write for the log of every user).
//
// A session's ID is its bearer credential and never leaves this package:
// responses carry the session's handle instead.
package session

import (
	"context"
	"math"
	"time"

	"connectrpc.com/connect"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	v2 "github.com/sergeyslonimsky/elara/internal/handler/v2"
	sessionv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/session/v1"
	sessionuc "github.com/sergeyslonimsky/elara/internal/usecase/session"
)

//go:generate mockgen -destination=mocks/handler_mock.go -package=session_mock -source=handler.go

type (
	authz interface {
		RequireAuthenticated(ctx context.Context) error
	}

	usecase interface {
		ListMine(ctx context.Context, actor domain.AuthInfo) ([]*domain.Session, error)
		RevokeMine(ctx context.Context, actor domain.AuthInfo, handle string) error
		RevokeMyOthers(ctx context.Context, actor domain.AuthInfo, currentID string) (int, error)
		ListForUser(ctx context.Context, actor domain.AuthInfo, userID string) ([]*domain.Session, error)
		Terminate(ctx context.Context, actor domain.AuthInfo, in sessionuc.TerminateInput) error
		ListEvents(
			ctx context.Context,
			actor domain.AuthInfo,
			in sessionuc.ListEventsInput,
		) (*domain.Page[*domain.SessionEvent], error)
	}
)

// Handler implements sessionv1connect.SessionServiceHandler.
type Handler struct {
	authz authz
	uc    usecase
}

func New(authz authz, uc usecase) *Handler {
	return &Handler{authz: authz, uc: uc}
}

func (h *Handler) ListMySessions(
	ctx context.Context,
	_ *connect.Request[sessionv1.ListMySessionsRequest],
) (*connect.Response[sessionv1.ListMySessionsResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	list, err := h.uc.ListMine(ctx, actor)
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	var currentID string
	if current, ok := authctx.SessionFromContext(ctx); ok {
		currentID = current.ID
	}

	now := time.Now()
	out := make([]*sessionv1.Session, 0, len(list))

	for _, sess := range list {
		pb := toProto(sess, now)
		pb.Current = currentID != "" && sess.ID == currentID
		out = append(out, pb)
	}

	return connect.NewResponse(&sessionv1.ListMySessionsResponse{Sessions: out}), nil
}

func (h *Handler) RevokeMySession(
	ctx context.Context,
	req *connect.Request[sessionv1.RevokeMySessionRequest],
) (*connect.Response[sessionv1.RevokeMySessionResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	if err := h.uc.RevokeMine(ctx, actor, req.Msg.GetHandle()); err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&sessionv1.RevokeMySessionResponse{}), nil
}

func (h *Handler) RevokeMyOtherSessions(
	ctx context.Context,
	_ *connect.Request[sessionv1.RevokeMyOtherSessionsRequest],
) (*connect.Response[sessionv1.RevokeMyOtherSessionsResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	current, ok := authctx.SessionFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, domain.ErrUnauthorized)
	}

	revoked, err := h.uc.RevokeMyOthers(ctx, actor, current.ID)
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&sessionv1.RevokeMyOtherSessionsResponse{
		RevokedCount: int32(min(revoked, math.MaxInt32)),
	}), nil
}

func (h *Handler) ListUserSessions(
	ctx context.Context,
	req *connect.Request[sessionv1.ListUserSessionsRequest],
) (*connect.Response[sessionv1.ListUserSessionsResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	list, err := h.uc.ListForUser(ctx, actor, req.Msg.GetUserId())
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	now := time.Now()
	out := make([]*sessionv1.Session, 0, len(list))

	for _, sess := range list {
		out = append(out, toProto(sess, now))
	}

	return connect.NewResponse(&sessionv1.ListUserSessionsResponse{Sessions: out}), nil
}

func (h *Handler) TerminateSession(
	ctx context.Context,
	req *connect.Request[sessionv1.TerminateSessionRequest],
) (*connect.Response[sessionv1.TerminateSessionResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	err = h.uc.Terminate(ctx, actor, sessionuc.TerminateInput{
		UserID: req.Msg.GetUserId(),
		Handle: req.Msg.GetHandle(),
		Reason: req.Msg.GetReason(),
	})
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&sessionv1.TerminateSessionResponse{}), nil
}

func (h *Handler) ListSessionEvents(
	ctx context.Context,
	req *connect.Request[sessionv1.ListSessionEventsRequest],
) (*connect.Response[sessionv1.ListSessionEventsResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	page, err := v2.PageParams(req.Msg.GetPagination(), domain.SortParams{})
	if err != nil {
		return nil, err
	}

	in := sessionuc.ListEventsInput{
		PageParams: page,
		UserID:     req.Msg.GetUserId(),
		Type:       eventTypeFromProto(req.Msg.GetType()),
	}

	if req.Msg.GetFrom() != nil {
		in.From = req.Msg.GetFrom().AsTime()
	}

	if req.Msg.GetTo() != nil {
		in.To = req.Msg.GetTo().AsTime()
	}

	result, err := h.uc.ListEvents(ctx, actor, in)
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	events := make([]*sessionv1.SessionEvent, 0, len(result.Items))
	for _, e := range result.Items {
		events = append(events, eventToProto(e))
	}

	return connect.NewResponse(&sessionv1.ListSessionEventsResponse{
		Events:     events,
		Pagination: v2.PageResponse(*result),
	}), nil
}

// actor gates the RPC on an authenticated session and returns the caller.
func (h *Handler) actor(ctx context.Context) (domain.AuthInfo, error) {
	if err := h.authz.RequireAuthenticated(ctx); err != nil {
		return domain.AuthInfo{}, err
	}

	actor, err := authctx.AuthInfoFromContext(ctx)
	if err != nil {
		return domain.AuthInfo{}, v2.ToConnectError(err)
	}

	return actor, nil
}
