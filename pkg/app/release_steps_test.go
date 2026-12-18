package app

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestReleaseStepsOrderMatchesShutdownContract pins the release order that
// Shutdown and closeAfterFailedStart share.
func TestReleaseStepsOrderMatchesShutdownContract(t *testing.T) {
	a := &App{logger: zap.NewNop()}
	var got []string
	for _, step := range a.releaseSteps() {
		got = append(got, step.name)
	}
	want := []string{
		stepExecutionFeed, stepManagedFeed, stepNotifications, stepAPIServer,
		stepRPCProxy, stepVerifier, stepMultichain, stepOrderBook, stepOperations,
		stepDetach, stepFetcher, stepEventBus, stepStorage, stepNodeFeed,
		stepClient, stepRPCArchive, stepEraSource,
	}
	require.Equal(t, want, got)
	require.Less(t, slices.Index(got, stepFetcher), slices.Index(got, stepEventBus), "fetcher is joined before the bus stops")
	require.Less(t, slices.Index(got, stepEventBus), slices.Index(got, stepStorage), "the bus drains before storage closes")
	require.Less(t, slices.Index(got, stepAPIServer), slices.Index(got, stepFetcher), "the API stops before the fetcher")
}

// TestReleaseStepsAreSafeWithNothingOpened: a failed start may have opened
// nothing, and each step must then do nothing.
func TestReleaseStepsAreSafeWithNothingOpened(t *testing.T) {
	a := &App{logger: zap.NewNop()}
	require.NotPanics(t, a.closeAfterFailedStart)
}
