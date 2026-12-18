package multichain

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var errRacingFailure = errors.New("failure racing a stop")

// gatedFailingIndexer waits for its gate, then fails.
type gatedFailingIndexer struct {
	lifecycleIndexer
	gate chan struct{}
}

func (g *gatedFailingIndexer) Run(context.Context) error {
	g.runs.Add(1)
	<-g.gate
	return errRacingFailure
}

// cancelledContext returns a context that has already ended, which makes a
// Stop give up waiting at once.
func cancelledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// requireNoFailureRecorded checks that a failure racing a Stop left no error
// state and reached no failure policy.
func requireNoFailureRecorded(t *testing.T, ci *ChainInstance, policyCalls *atomic.Int32) {
	t.Helper()
	ci.statusMu.RLock()
	defer ci.statusMu.RUnlock()
	require.NotEqual(t, StatusError, ci.status)
	require.NoError(t, ci.lastError)
	require.Nil(t, ci.lastErrorAt)
	require.False(t, ci.restartSuppressed)
	require.EqualValues(t, 0, policyCalls.Load(), "the failure policy saw a failure of a stopped chain")
}

// TestFactoryFailureAfterStopKeepsStopped: Stop gives up waiting for the
// start, so the chain is Stopped; the factory then fails. The failure must
// not turn the chain into Error nor reach the failure policy.
func TestFactoryFailureAfterStopKeepsStopped(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	factory := func(context.Context, *ChainConfig) (Indexer, error) {
		close(entered)
		<-release
		return nil, errRacingFailure
	}
	ci := NewChainInstance(testChainConfig("factory-fail"), factory, zap.NewNop())
	var policyCalls atomic.Int32
	ci.onFailure = func(string, error) bool { policyCalls.Add(1); return false }

	startErr := make(chan error, 1)
	go func() { startErr <- ci.Start(t.Context()) }()
	<-entered
	require.NoError(t, ci.Stop(cancelledContext()))
	require.Equal(t, StatusStopped, ci.Status())
	close(release)

	require.ErrorIs(t, <-startErr, ErrChainStopped)
	require.Equal(t, StatusStopped, ci.Status())
	requireNoFailureRecorded(t, ci, &policyCalls)
}

// TestRunFailureAfterStopKeepsStopped: the indexer fails after Stop has given
// up waiting for it and marked the chain Stopped. The failure is dropped.
func TestRunFailureAfterStopKeepsStopped(t *testing.T) {
	idx := &gatedFailingIndexer{lifecycleIndexer: *newLifecycleIndexer(), gate: make(chan struct{})}
	stopIndexerBus(t, &idx.lifecycleIndexer)
	var ci *ChainInstance
	var once sync.Once
	hook := zap.Hooks(func(e zapcore.Entry) error {
		// "indexer error" is logged after the run checked its context and
		// before it records the failure.
		if e.Message == "indexer error" {
			once.Do(func() { _ = ci.Stop(cancelledContext()) })
		}
		return nil
	})
	ci = NewChainInstance(testChainConfig("run-fail"), func(context.Context, *ChainConfig) (Indexer, error) {
		return idx, nil
	}, zap.New(discardCore(), hook))
	var policyCalls atomic.Int32
	ci.onFailure = func(string, error) bool { policyCalls.Add(1); return false }

	require.NoError(t, ci.Start(t.Context()))
	close(idx.gate)
	ci.runningWg.Wait()

	require.Equal(t, StatusStopped, ci.Status())
	requireNoFailureRecorded(t, ci, &policyCalls)
}

// TestRunFailureDuringStopKeepsStopping: the indexer fails while a Stop that
// has claimed the chain still waits for it. The status stays Stopping until
// Stop ends it, and the failure policy is not asked.
func TestRunFailureDuringStopKeepsStopping(t *testing.T) {
	idx := &gatedFailingIndexer{lifecycleIndexer: *newLifecycleIndexer(), gate: make(chan struct{})}
	var ci *ChainInstance
	stopClaimed, inHook := make(chan struct{}), make(chan struct{})
	var claimOnce, failOnce sync.Once
	var statusAfterFailure atomic.Value
	hook := zap.Hooks(func(e zapcore.Entry) error {
		switch e.Message {
		case "stopping chain instance":
			claimOnce.Do(func() { close(stopClaimed) })
		case "indexer error":
			// The run passed its context check; hold it here until a Stop
			// has claimed the chain, then let it record the failure.
			failOnce.Do(func() { close(inHook); <-stopClaimed })
		case "indexer stopped":
			// Logged after the failure was recorded or dropped, while Stop
			// still waits for the run, so Stop has not written Stopped yet.
			statusAfterFailure.Store(ci.Status())
		}
		return nil
	})
	ci = NewChainInstance(testChainConfig("run-fail-stopping"), func(context.Context, *ChainConfig) (Indexer, error) {
		return idx, nil
	}, zap.New(discardCore(), hook))
	var policyCalls atomic.Int32
	ci.onFailure = func(string, error) bool { policyCalls.Add(1); return false }

	require.NoError(t, ci.Start(t.Context()))
	close(idx.gate)
	<-inHook
	stopDone := make(chan error, 1)
	go func() { stopDone <- ci.Stop(t.Context()) }()
	require.NoError(t, <-stopDone)

	require.Equal(t, StatusStopping, statusAfterFailure.Load(), "the failure replaced Stopping")
	require.Equal(t, StatusStopped, ci.Status())
	requireNoFailureRecorded(t, ci, &policyCalls)
}

// TestStaleRunFailureKeepsNewStart: a run of an old generation passes its
// context check, Stop gives up on it and a new Start reaches Syncing; only then
// does the old run record its failure. The failure belongs to the old
// generation and must neither touch the new start's status nor reach the
// failure policy.
func TestStaleRunFailureKeepsNewStart(t *testing.T) {
	old := &gatedFailingIndexer{lifecycleIndexer: *newLifecycleIndexer(), gate: make(chan struct{})}
	stopIndexerBus(t, &old.lifecycleIndexer)
	next := newLifecycleIndexer()
	var calls atomic.Int32
	factory := func(context.Context, *ChainConfig) (Indexer, error) {
		if calls.Add(1) == 1 {
			return old, nil
		}
		return next, nil
	}
	var ci *ChainInstance
	inHook, release, oldDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var holdOnce, doneOnce sync.Once
	hook := zap.Hooks(func(e zapcore.Entry) error {
		switch e.Message {
		case "indexer error":
			// The old run passed its context check and is about to record.
			holdOnce.Do(func() { close(inHook); <-release })
		case "indexer stopped":
			doneOnce.Do(func() { close(oldDone) })
		}
		return nil
	})
	ci = NewChainInstance(testChainConfig("stale-run"), factory, zap.New(discardCore(), hook))
	var policyCalls atomic.Int32
	ci.onFailure = func(string, error) bool { policyCalls.Add(1); return true }

	require.NoError(t, ci.Start(t.Context()))
	close(old.gate)
	<-inHook
	require.NoError(t, ci.Stop(cancelledContext()))
	require.Equal(t, StatusStopped, ci.Status())
	require.NoError(t, ci.Start(t.Context()))
	require.Equal(t, StatusSyncing, ci.Status())

	close(release)
	<-oldDone // the old run has handled its failure

	require.Equal(t, StatusSyncing, ci.Status(), "the old run's failure replaced the new start's status")
	requireNoFailureRecorded(t, ci, &policyCalls)

	stopCtx, cancel := context.WithTimeout(t.Context(), lifecycleWithin)
	defer cancel()
	require.NoError(t, ci.Stop(stopCtx))
}

// stopIndexerBus stops the event bus of an indexer whose Stop used an already
// ended context. Such a Stop can return while Start's tail still owns the
// start (instance.go:188-196) and then never closes the indexer, so goleak
// would see the bus. Production code is not changed here.
func stopIndexerBus(t *testing.T, idx *lifecycleIndexer) {
	t.Helper()
	t.Cleanup(idx.bus.Stop)
}
