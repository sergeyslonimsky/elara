package pat_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestService_MarkUsedInFlight holds the first request of PAT p1 inside
// MarkUsed and sends a second request meanwhile.
func TestService_MarkUsedInFlight(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		secondID string
		// secondRecords says whether the second request writes its use.
		secondRecords bool
	}{
		{name: "a concurrent request of the same pat skips recording", secondID: "p1"},
		{name: "a concurrent request of another pat records its use", secondID: "p2", secondRecords: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			svc := m.service()

			first := activePAT()
			second := activePAT()
			second.ID = tt.secondID

			inline := func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
			m.txm.EXPECT().WithReadTx(gomock.Any(), gomock.Any()).DoAndReturn(inline).AnyTimes()
			m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(inline).AnyTimes()
			m.pats.EXPECT().Validate(gomock.Any(), "first").Return(first, nil).AnyTimes()
			m.pats.EXPECT().Validate(gomock.Any(), "second").Return(second, nil)
			m.users.EXPECT().GetByID(gomock.Any(), ownerUUID).Return(activeOwner(), nil).AnyTimes()
			m.pats.EXPECT().UseDue(gomock.Any()).Return(true).AnyTimes()

			entered := make(chan struct{})
			release := make(chan struct{})

			m.pats.EXPECT().MarkUsed(gomock.Any(), "p1", patIP).DoAndReturn(
				func(context.Context, string, string) error {
					close(entered)
					<-release

					return nil
				},
			)

			if tt.secondRecords {
				m.pats.EXPECT().MarkUsed(gomock.Any(), tt.secondID, patIP).Return(nil)
			}

			// Once the first record is done, p1 records again.
			m.pats.EXPECT().MarkUsed(gomock.Any(), "p1", patIP).Return(nil)

			done := make(chan error, 1)

			go func() {
				_, err := svc.Authenticate(t.Context(), "first", patIP)
				done <- err
			}()

			<-entered

			got, err := svc.Authenticate(t.Context(), "second", patIP)
			require.NoError(t, err)
			assert.Equal(t, tt.secondID, got.PAT.PATID)

			close(release)
			require.NoError(t, <-done)

			_, err = svc.Authenticate(t.Context(), "first", patIP)
			require.NoError(t, err)
		})
	}
}
