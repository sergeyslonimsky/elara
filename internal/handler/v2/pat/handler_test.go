package pat_test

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
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/v2/pat"
	pat_mock "github.com/sergeyslonimsky/elara/internal/handler/v2/pat/mocks"
	patv1 "github.com/sergeyslonimsky/elara/internal/proto/elara/pat/v1"
	patuc "github.com/sergeyslonimsky/elara/internal/usecase/pat"
)

var (
	ownerUUID  = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	ownerActor = domain.AuthInfo{UserID: ownerUUID.String(), Email: "owner@example.com", Name: "Owner"}

	created  = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	expires  = created.Add(48 * time.Hour)
	lastUsed = created.Add(time.Hour)

	errUnauthenticated = connect.NewError(connect.CodeUnauthenticated, domain.ErrUnauthorized)
)

type mocks struct {
	authz *pat_mock.Mockauthz
	uc    *pat_mock.Mockusecase
}

func withOwner(ctx context.Context) context.Context {
	return authctx.WithSession(ctx, &domain.Session{}, &domain.User{
		ID:          ownerUUID,
		Email:       "owner@example.com",
		DisplayName: "Owner",
	})
}

func domainPAT() *domain.PAT {
	return &domain.PAT{
		ID:         "p1",
		UserID:     ownerUUID.String(),
		Name:       "laptop",
		SecretHash: "must-never-leave-the-server",
		Scope:      domain.PATScope{ReadOnly: true, Namespaces: []string{"prod"}},
		CreatedAt:  created,
		ExpiresAt:  expires,
		LastUsedAt: &lastUsed,
		LastUsedIP: "10.0.0.1",
	}
}

func protoPAT() *patv1.PersonalAccessToken {
	return &patv1.PersonalAccessToken{
		Id:         "p1",
		Name:       "laptop",
		Scope:      &patv1.Scope{ReadOnly: true, Namespaces: []string{"prod"}},
		CreatedAt:  timestamppb.New(created),
		ExpiresAt:  timestamppb.New(expires),
		LastUsedAt: timestamppb.New(lastUsed),
		LastUsedIp: "10.0.0.1",
	}
}

// runCase is the shared test body: build the handler, call the RPC, check
// the connect code or the response.
func runCase(
	t *testing.T,
	mockFunc func(ctx context.Context, m mocks) context.Context,
	call func(ctx context.Context, h *pat.Handler) (proto.Message, error),
	wantCode connect.Code,
	want proto.Message,
) {
	t.Helper()

	ctrl := gomock.NewController(t)
	m := mocks{authz: pat_mock.NewMockauthz(ctrl), uc: pat_mock.NewMockusecase(ctrl)}
	ctx := mockFunc(t.Context(), m)

	got, err := call(ctx, pat.New(m.authz, m.uc))

	if wantCode != 0 {
		require.Error(t, err)
		assert.Equal(t, wantCode, connect.CodeOf(err))

		return
	}

	require.NoError(t, err)
	assert.True(t, proto.Equal(want, got), "got %v, want %v", got, want)
}

func TestHandler_IssuePAT(t *testing.T) {
	t.Parallel()

	call := func(req *patv1.IssuePATRequest) func(context.Context, *pat.Handler) (proto.Message, error) {
		return func(ctx context.Context, h *pat.Handler) (proto.Message, error) {
			resp, err := h.IssuePAT(ctx, connect.NewRequest(req))
			if err != nil {
				return nil, err
			}

			return resp.Msg, nil
		}
	}

	tests := []struct {
		name     string
		req      *patv1.IssuePATRequest
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
		want     *patv1.IssuePATResponse
	}{
		{
			name: "issues for the caller and returns the secret once",
			req: &patv1.IssuePATRequest{
				Name:      "laptop",
				Scope:     &patv1.Scope{ReadOnly: true, Namespaces: []string{"prod"}},
				ExpiresAt: timestamppb.New(expires),
			},
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().Issue(ctx, ownerActor, patuc.IssueInput{
					Name:      "laptop",
					Scope:     domain.PATScope{ReadOnly: true, Namespaces: []string{"prod"}},
					ExpiresAt: &expires,
				}).Return(domainPAT(), "elp_raw", nil)

				return ctx
			},
			want: &patv1.IssuePATResponse{Pat: protoPAT(), Secret: "elp_raw"},
		},
		{
			name: "omitted expiry and scope reach the usecase as zero values",
			req:  &patv1.IssuePATRequest{Name: "laptop"},
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().Issue(ctx, ownerActor, patuc.IssueInput{Name: "laptop"}).
					Return(domainPAT(), "elp_raw", nil)

				return ctx
			},
			want: &patv1.IssuePATResponse{Pat: protoPAT(), Secret: "elp_raw"},
		},
		{
			name: "expiry above the max is invalid argument",
			req:  &patv1.IssuePATRequest{Name: "laptop", ExpiresAt: timestamppb.New(expires)},
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().Issue(ctx, ownerActor, gomock.AssignableToTypeOf(patuc.IssueInput{})).
					Return(nil, "", domain.NewValidationError("expiresAt", "expires_at must be at most 8760h0m0s from now"))

				return ctx
			},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name: "unauthenticated is denied before the usecase",
			req:  &patv1.IssuePATRequest{Name: "laptop"},
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "authenticated-check rejection wins even with a user in context",
			req:  &patv1.IssuePATRequest{Name: "laptop"},
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(errUnauthenticated)

				return ctx
			},
			wantCode: connect.CodeUnauthenticated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runCase(t, tt.mockFunc, call(tt.req), tt.wantCode, tt.want)
		})
	}
}

func TestHandler_ListMyPATs(t *testing.T) {
	t.Parallel()

	call := func(ctx context.Context, h *pat.Handler) (proto.Message, error) {
		resp, err := h.ListMyPATs(ctx, connect.NewRequest(&patv1.ListMyPATsRequest{}))
		if err != nil {
			return nil, err
		}

		return resp.Msg, nil
	}

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
		want     *patv1.ListMyPATsResponse
	}{
		{
			name: "lists the caller's pats without any secret",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListMine(ctx, ownerActor).Return([]*domain.PAT{domainPAT()}, nil)

				return ctx
			},
			want: &patv1.ListMyPATsResponse{Pats: []*patv1.PersonalAccessToken{protoPAT()}},
		},
		{
			name: "never-used pat has no last-used time",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				p := domainPAT()
				p.LastUsedAt, p.LastUsedIP = nil, ""
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListMine(ctx, ownerActor).Return([]*domain.PAT{p}, nil)

				return ctx
			},
			want: &patv1.ListMyPATsResponse{Pats: []*patv1.PersonalAccessToken{{
				Id:        "p1",
				Name:      "laptop",
				Scope:     &patv1.Scope{ReadOnly: true, Namespaces: []string{"prod"}},
				CreatedAt: timestamppb.New(created),
				ExpiresAt: timestamppb.New(expires),
			}}},
		},
		{
			name: "usecase failure is internal",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListMine(ctx, ownerActor).Return(nil, errors.New("db down"))

				return ctx
			},
			wantCode: connect.CodeInternal,
		},
		{
			name: "unauthenticated is denied before the usecase",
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

			runCase(t, tt.mockFunc, call, tt.wantCode, tt.want)
		})
	}
}

func TestHandler_RevokeMyPAT(t *testing.T) {
	t.Parallel()

	call := func(ctx context.Context, h *pat.Handler) (proto.Message, error) {
		resp, err := h.RevokeMyPAT(ctx, connect.NewRequest(&patv1.RevokeMyPATRequest{Id: "p1"}))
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
			name: "revokes the caller's pat",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeMine(ctx, ownerActor, "p1").Return(nil)

				return ctx
			},
		},
		{
			name: "another user's pat is not found",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeMine(ctx, ownerActor, "p1").Return(domain.ErrNotFound)

				return ctx
			},
			wantCode: connect.CodeNotFound,
		},
		{
			name: "unauthenticated is denied before the usecase",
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

			runCase(t, tt.mockFunc, call, tt.wantCode, &patv1.RevokeMyPATResponse{})
		})
	}
}

func TestHandler_ListUserPATs(t *testing.T) {
	t.Parallel()

	call := func(ctx context.Context, h *pat.Handler) (proto.Message, error) {
		resp, err := h.ListUserPATs(ctx, connect.NewRequest(&patv1.ListUserPATsRequest{UserId: "target"}))
		if err != nil {
			return nil, err
		}

		return resp.Msg, nil
	}

	tests := []struct {
		name     string
		mockFunc func(ctx context.Context, m mocks) context.Context
		wantCode connect.Code
		want     *patv1.ListUserPATsResponse
	}{
		{
			name: "lists the target user's pats",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListForUser(ctx, ownerActor, "target").Return([]*domain.PAT{domainPAT()}, nil)

				return ctx
			},
			want: &patv1.ListUserPATsResponse{Pats: []*patv1.PersonalAccessToken{protoPAT()}},
		},
		{
			name: "actor without manage-user rights is permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListForUser(ctx, ownerActor, "target").Return(nil, domain.ErrForbidden)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "anti-escalation is permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().ListForUser(ctx, ownerActor, "target").Return(nil, domain.ErrPermissionEscalation)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "unauthenticated is denied before the usecase",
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

			runCase(t, tt.mockFunc, call, tt.wantCode, tt.want)
		})
	}
}

func TestHandler_RevokeUserPAT(t *testing.T) {
	t.Parallel()

	call := func(ctx context.Context, h *pat.Handler) (proto.Message, error) {
		resp, err := h.RevokeUserPAT(ctx, connect.NewRequest(&patv1.RevokeUserPATRequest{UserId: "target", Id: "p1"}))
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
			name: "revokes the target user's pat",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeForUser(ctx, ownerActor, "target", "p1").Return(nil)

				return ctx
			},
		},
		{
			name: "actor without manage-user rights is permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeForUser(ctx, ownerActor, "target", "p1").Return(domain.ErrForbidden)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "anti-escalation is permission denied",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeForUser(ctx, ownerActor, "target", "p1").Return(domain.ErrPermissionEscalation)

				return ctx
			},
			wantCode: connect.CodePermissionDenied,
		},
		{
			name: "pat of another user is not found",
			mockFunc: func(ctx context.Context, m mocks) context.Context {
				ctx = withOwner(ctx)
				m.authz.EXPECT().RequireAuthenticated(ctx).Return(nil)
				m.uc.EXPECT().RevokeForUser(ctx, ownerActor, "target", "p1").Return(domain.ErrNotFound)

				return ctx
			},
			wantCode: connect.CodeNotFound,
		},
		{
			name: "unauthenticated is denied before the usecase",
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

			runCase(t, tt.mockFunc, call, tt.wantCode, &patv1.RevokeUserPATResponse{})
		})
	}
}
