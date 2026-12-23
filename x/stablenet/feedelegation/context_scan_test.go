package feedelegation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// headOnly answers the head and panics on any other read.
type headOnly struct{ Backend }

func (headOnly) GetLatestHeight(context.Context) (uint64, error) { return 1000, nil }

func TestStatsScanStopsOnAnEndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := NewStats(headOnly{}).scan(ctx, 0, 0, nil)
	require.ErrorIs(t, err, context.Canceled)
}
