package interceptor_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/handler/v2/interceptor"
)

func TestRecoveryInterceptor_WrapStreamingHandler(t *testing.T) {
	t.Parallel()

	const secret = "db password is hunter2"

	tests := []struct {
		name     string
		handler  connect.StreamingHandlerFunc
		wantCode connect.Code
		wantErr  string
	}{
		{
			name: "panic with string value is hidden",
			handler: func(context.Context, connect.StreamingHandlerConn) error {
				panic(secret)
			},
			wantCode: connect.CodeInternal,
			wantErr:  "internal error",
		},
		{
			name: "panic with error value is hidden",
			handler: func(context.Context, connect.StreamingHandlerConn) error {
				panic(errors.New(secret))
			},
			wantCode: connect.CodeInternal,
			wantErr:  "internal error",
		},
		{
			name: "handler error passes through",
			handler: func(context.Context, connect.StreamingHandlerConn) error {
				return connect.NewError(connect.CodeNotFound, errors.New("missing"))
			},
			wantCode: connect.CodeNotFound,
			wantErr:  "missing",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conn := &stubStreamingHandlerConn{procedure: "/test.v1.Service/Stream", ctx: t.Context()}
			wrapped := interceptor.NewRecoveryInterceptor().WrapStreamingHandler(tt.handler)

			err := wrapped(t.Context(), conn)

			require.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, tt.wantCode, connect.CodeOf(err))
			assert.NotContains(t, err.Error(), secret)
		})
	}
}
