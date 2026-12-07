// Package pat serves the ConnectRPC API for users' personal access tokens.
// Every RPC requires an authenticated session (authz.RequireAuthenticated);
// acting on another user's PATs is further authorized by the usecase
// (authz.Scope.RequireManageUser), like managing that user's account.
package pat

import (
	"context"
	"net"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	v2 "github.com/sergeyslonimsky/elara/internal/handler/v2"
	patv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/pat/v1"
	patuc "github.com/sergeyslonimsky/elara/internal/usecase/pat"
)

//go:generate mockgen -destination=mocks/handler_mock.go -package=pat_mock -source=handler.go

type (
	authz interface {
		RequireAuthenticated(ctx context.Context) error
	}

	usecase interface {
		Issue(ctx context.Context, actor domain.AuthInfo, in patuc.IssueInput) (*domain.PAT, string, error)
		ListMine(ctx context.Context, actor domain.AuthInfo) ([]*domain.PAT, error)
		RevokeMine(ctx context.Context, actor domain.AuthInfo, id string) error
		ListForUser(ctx context.Context, actor domain.AuthInfo, userID string) ([]*domain.PAT, error)
		RevokeForUser(ctx context.Context, actor domain.AuthInfo, userID, id string) error
	}
)

// Handler implements patv1connect.PATServiceHandler.
type Handler struct {
	authz authz
	uc    usecase
}

func New(authz authz, uc usecase) *Handler {
	return &Handler{authz: authz, uc: uc}
}

func (h *Handler) IssuePAT(
	ctx context.Context,
	req *connect.Request[patv1.IssuePATRequest],
) (*connect.Response[patv1.IssuePATResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	var expiresAt *time.Time
	if req.Msg.GetExpiresAt() != nil {
		expiresAt = new(req.Msg.GetExpiresAt().AsTime())
	}

	in := patuc.IssueInput{
		Name: req.Msg.GetName(),
		Scope: domain.PATScope{
			ReadOnly:   req.Msg.GetScope().GetReadOnly(),
			Namespaces: req.Msg.GetScope().GetNamespaces(),
		},
		ExpiresAt: expiresAt,
		IP:        peerHost(req.Peer().Addr),
	}

	pat, secret, err := h.uc.Issue(ctx, actor, in)
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&patv1.IssuePATResponse{
		Pat:    toProto(pat),
		Secret: secret,
	}), nil
}

func (h *Handler) ListMyPATs(
	ctx context.Context,
	_ *connect.Request[patv1.ListMyPATsRequest],
) (*connect.Response[patv1.ListMyPATsResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	list, err := h.uc.ListMine(ctx, actor)
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&patv1.ListMyPATsResponse{Pats: toProtoList(list)}), nil
}

func (h *Handler) RevokeMyPAT(
	ctx context.Context,
	req *connect.Request[patv1.RevokeMyPATRequest],
) (*connect.Response[patv1.RevokeMyPATResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	if err := h.uc.RevokeMine(ctx, actor, req.Msg.GetId()); err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&patv1.RevokeMyPATResponse{}), nil
}

func (h *Handler) ListUserPATs(
	ctx context.Context,
	req *connect.Request[patv1.ListUserPATsRequest],
) (*connect.Response[patv1.ListUserPATsResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	list, err := h.uc.ListForUser(ctx, actor, req.Msg.GetUserId())
	if err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&patv1.ListUserPATsResponse{Pats: toProtoList(list)}), nil
}

func (h *Handler) RevokeUserPAT(
	ctx context.Context,
	req *connect.Request[patv1.RevokeUserPATRequest],
) (*connect.Response[patv1.RevokeUserPATResponse], error) {
	actor, err := h.actor(ctx)
	if err != nil {
		return nil, err
	}

	if err := h.uc.RevokeForUser(ctx, actor, req.Msg.GetUserId(), req.Msg.GetId()); err != nil {
		return nil, v2.ToConnectError(err)
	}

	return connect.NewResponse(&patv1.RevokeUserPATResponse{}), nil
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

func toProtoList(list []*domain.PAT) []*patv1.PersonalAccessToken {
	out := make([]*patv1.PersonalAccessToken, 0, len(list))
	for _, p := range list {
		out = append(out, toProto(p))
	}

	return out
}

func toProto(p *domain.PAT) *patv1.PersonalAccessToken {
	out := &patv1.PersonalAccessToken{
		Id:   p.ID,
		Name: p.Name,
		Scope: &patv1.Scope{
			ReadOnly:   p.Scope.ReadOnly,
			Namespaces: p.Scope.Namespaces,
		},
		CreatedAt:  timestamppb.New(p.CreatedAt),
		ExpiresAt:  timestamppb.New(p.ExpiresAt),
		LastUsedIp: p.LastUsedIP,
	}

	if p.LastUsedAt != nil {
		out.LastUsedAt = timestamppb.New(*p.LastUsedAt)
	}

	return out
}

// peerHost strips the port from a peer address; an address without one is
// returned as is.
func peerHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}

	return host
}
