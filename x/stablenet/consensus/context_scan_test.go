package consensus

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProposerCountStopsOnAnEndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := NewStore(nil, nil).proposerCounts(ctx, 0, 1000)
	require.ErrorIs(t, err, context.Canceled)
}
