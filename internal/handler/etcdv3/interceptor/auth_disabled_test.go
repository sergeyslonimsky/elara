package interceptor_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/handler/etcdv3/interceptor"
)

func TestAuthDisabledInterceptor_Unary(t *testing.T) {
	t.Parallel()

	var got *domain.Principal

	handler := func(ctx context.Context, _ any) (any, error) {
		got, _ = authctx.PrincipalFromContext(ctx)

		return struct{}{}, nil
	}

	_, err := interceptor.NewAuthDisabledInterceptor().Unary()(
		t.Context(), struct{}{}, &grpc.UnaryServerInfo{}, handler,
	)
	require.NoError(t, err)
	assert.Equal(t, &domain.Principal{Kind: domain.PrincipalAuthDisabled}, got)
}

type ctxStream struct {
	grpc.ServerStream

	ctx context.Context //nolint:containedctx // a ServerStream returns its context
}

func (s ctxStream) Context() context.Context { return s.ctx }

func TestAuthDisabledInterceptor_Stream(t *testing.T) {
	t.Parallel()

	var got *domain.Principal

	handler := func(_ any, ss grpc.ServerStream) error {
		got, _ = authctx.PrincipalFromContext(ss.Context())

		return nil
	}

	err := interceptor.NewAuthDisabledInterceptor().Stream()(
		nil, ctxStream{ctx: t.Context()}, &grpc.StreamServerInfo{}, handler,
	)
	require.NoError(t, err)
	assert.Equal(t, &domain.Principal{Kind: domain.PrincipalAuthDisabled}, got)
}
