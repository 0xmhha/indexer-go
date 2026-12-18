package multichain

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

const (
	lifecycleWithin = 10 * time.Second
	lifecycleNever  = 100 * time.Millisecond
	lifecycleTick   = time.Millisecond
)

// lifecycleIndexer counts its calls and reports any height read after Close.
type lifecycleIndexer struct {
	bus    *events.EventBus
	runs   atomic.Int32
	closes atomic.Int32
	// afterClose counts NodeHeight and IndexedHeight calls made after Close.
	afterClose atomic.Int32
	// nodeEntered and nodeGate, when set, make NodeHeight announce itself and
	// wait for the gate.
	nodeEntered chan struct{}
	nodeGate    chan struct{}
	enterOnce   sync.Once
}

func newLifecycleIndexer() *lifecycleIndexer {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	return &lifecycleIndexer{bus: bus}
}

func (l *lifecycleIndexer) Run(ctx context.Context) error {
	l.runs.Add(1)
	<-ctx.Done()
	return ctx.Err()
}

func (l *lifecycleIndexer) Close() {
	l.closes.Add(1)
	l.bus.Stop()
}

func (l *lifecycleIndexer) IndexedHeight(context.Context) (uint64, error) {
	if l.closes.Load() > 0 {
		l.afterClose.Add(1)
	}
	return 1, nil
}

func (l *lifecycleIndexer) NodeHeight(context.Context) (uint64, error) {
	if l.closes.Load() > 0 {
		l.afterClose.Add(1)
	}
	if l.nodeGate != nil {
		l.enterOnce.Do(func() { close(l.nodeEntered) })
		<-l.nodeGate
	}
	if l.closes.Load() > 0 {
		l.afterClose.Add(1)
	}
	return 1, nil
}

func (l *lifecycleIndexer) Store() port.QueryStore     { return nil }
func (l *lifecycleIndexer) EventBus() *events.EventBus { return l.bus }

// TestStopDuringStartLeavesNoZombie: a Stop that arrives while the factory
// still builds the indexer ends with a stopped chain and a closed indexer,
// not a running one reported as stopped.
func TestStopDuringStartLeavesNoZombie(t *testing.T) {
	idx := newLifecycleIndexer()
	entered, release := make(chan struct{}), make(chan struct{})
	factory := func(context.Context, *ChainConfig) (Indexer, error) {
		close(entered)
		<-release
		return idx, nil
	}
	ci := NewChainInstance(testChainConfig("zombie"), factory, zap.NewNop())

	ctx, cancel := context.WithTimeout(t.Context(), lifecycleWithin)
	defer cancel()
	startErr := make(chan error, 1)
	go func() { startErr <- ci.Start(ctx) }()
	<-entered

	stopDone := make(chan error, 1)
	go func() { stopDone <- ci.Stop(ctx) }()
	// Stop waits for the start to finish.
	require.Never(t, func() bool { return len(stopDone) > 0 }, lifecycleNever, lifecycleTick,
		"Stop returned while the factory was still building the indexer")
	close(release)

	require.ErrorIs(t, <-startErr, ErrChainStopped)
	require.NoError(t, <-stopDone)
	require.Equal(t, StatusStopped, ci.Status())
	require.Nil(t, ci.runningIndexer())
	require.EqualValues(t, 1, idx.closes.Load(), "the indexer the factory built is closed once")
	require.EqualValues(t, 0, idx.runs.Load(), "a stopped start never runs the indexer")
}

// discardCore is an enabled core that drops entries; zap runs hooks only for
// entries a core accepts, which the no-op logger never does.
func discardCore() zapcore.Core {
	return zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()),
		zapcore.AddSync(io.Discard), zapcore.DebugLevel)
}

// TestStartDuringCancelledStartTailIsRefused: while a Stop is still in
// progress, a cancelled start that has closed its indexer must not make the
// chain look stopped. A Start issued at that moment (from the log hook of the
// cancelled start, so the order is fixed without sleeping) is refused, and
// the stopped chain runs no indexer.
func TestStartDuringCancelledStartTailIsRefused(t *testing.T) {
	first, second := newLifecycleIndexer(), newLifecycleIndexer()
	// second is never handed to a ChainInstance (the factory runs once), so no
	// production Stop closes it; stop its bus here. The others are closed by
	// ChainInstance.Stop, which goleak must keep checking.
	t.Cleanup(second.bus.Stop)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	factory := func(context.Context, *ChainConfig) (Indexer, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return first, nil
		}
		return second, nil
	}

	ctx, cancel := context.WithTimeout(t.Context(), lifecycleWithin)
	defer cancel()
	var ci *ChainInstance
	secondErr := make(chan error, 1)
	var once sync.Once
	hook := zap.Hooks(func(e zapcore.Entry) error {
		if e.Message == "chain instance stopped while starting" {
			once.Do(func() { secondErr <- ci.Start(ctx) })
		}
		return nil
	})
	ci = NewChainInstance(testChainConfig("tail"), factory, zap.New(discardCore(), hook))

	startErr := make(chan error, 1)
	go func() { startErr <- ci.Start(ctx) }()
	<-entered
	stopDone := make(chan error, 1)
	go func() { stopDone <- ci.Stop(ctx) }()
	require.Never(t, func() bool { return len(stopDone) > 0 }, lifecycleNever, lifecycleTick,
		"Stop returned while the factory was still building the indexer")
	close(release)

	require.ErrorIs(t, <-startErr, ErrChainStopped)
	require.ErrorIs(t, <-secondErr, ErrChainAlreadyRunning, "a Start during the Stop is refused")
	require.NoError(t, <-stopDone)
	require.Equal(t, StatusStopped, ci.Status())
	require.Nil(t, ci.runningIndexer())
	require.EqualValues(t, 1, calls.Load(), "the refused Start never reaches the factory")
	require.EqualValues(t, 1, first.closes.Load())
	require.EqualValues(t, 0, second.runs.Load(), "no second indexer runs after Stop")
}

// TestStopTimedOutDuringStartTailClosesIndexer: Stop runs, with an already
// ended context, after Start has handed the indexer to the run goroutine but
// before Start returns (fixed from the log of its last step, so the order
// needs no sleeping). Stop gives up waiting for the start, yet the indexer
// must still be closed once its run has ended, and the chain must hold none.
func TestStopTimedOutDuringStartTailClosesIndexer(t *testing.T) {
	idx := newLifecycleIndexer()
	var ci *ChainInstance
	var once sync.Once
	stopErr := make(chan error, 1)
	hook := zap.Hooks(func(e zapcore.Entry) error {
		if e.Message == "chain instance started successfully" {
			once.Do(func() { stopErr <- ci.Stop(cancelledContext()) })
		}
		return nil
	})
	ci = NewChainInstance(testChainConfig("stop-tail"), func(context.Context, *ChainConfig) (Indexer, error) {
		return idx, nil
	}, zap.New(discardCore(), hook))

	require.NoError(t, ci.Start(t.Context()))
	require.NoError(t, <-stopErr)

	require.Equal(t, StatusStopped, ci.Status())
	require.Eventually(t, func() bool { return idx.closes.Load() == 1 }, lifecycleWithin, lifecycleTick,
		"the started indexer was never closed")
	require.Never(t, func() bool { return idx.closes.Load() > 1 }, lifecycleNever, lifecycleTick, "closed more than once")
	require.Nil(t, ci.runningIndexer(), "the stopped chain still holds its indexer")
}

// TestConcurrentStartStopHasNoRace: starts and stops from several
// goroutines neither panic nor race (run with -race).
func TestConcurrentStartStopHasNoRace(t *testing.T) {
	var mu sync.Mutex
	var built []*lifecycleIndexer
	factory := func(context.Context, *ChainConfig) (Indexer, error) {
		idx := newLifecycleIndexer()
		mu.Lock()
		built = append(built, idx)
		mu.Unlock()
		return idx, nil
	}
	ci := NewChainInstance(testChainConfig("race"), factory, zap.NewNop())
	ctx, cancel := context.WithTimeout(t.Context(), lifecycleWithin)
	defer cancel()

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 5 {
				_ = ci.Start(ctx)
				_ = ci.Stop(ctx)
			}
		})
	}
	wg.Wait()
	require.NoError(t, ci.Stop(ctx))

	mu.Lock()
	defer mu.Unlock()
	for i, idx := range built {
		require.EqualValues(t, 1, idx.closes.Load(), "indexer %d closed once", i)
	}
}

// TestStopJoinsMetricsTracker: Stop waits for the metrics tracker, which may
// be reading heights, before it closes the indexer.
func TestStopJoinsMetricsTracker(t *testing.T) {
	idx := newLifecycleIndexer()
	idx.nodeEntered, idx.nodeGate = make(chan struct{}), make(chan struct{})
	factory := func(context.Context, *ChainConfig) (Indexer, error) { return idx, nil }
	ci := NewChainInstance(testChainConfig("tracker"), factory, zap.NewNop())

	ctx, cancel := context.WithTimeout(t.Context(), lifecycleWithin)
	defer cancel()
	require.NoError(t, ci.Start(ctx))
	// The tracker subscribes inside the run goroutine; an event published
	// before that would be lost.
	require.Eventually(t, func() bool {
		for _, info := range idx.bus.GetAllSubscriberInfo() {
			if info.ID == "chain-tracker-metrics" {
				return true
			}
		}
		return false
	}, lifecycleWithin, lifecycleTick)
	require.True(t, idx.bus.Publish(events.NewBlockEvent(types.NewBlockWithHeader(&types.Header{}))))
	select {
	case <-idx.nodeEntered:
	case <-time.After(lifecycleWithin):
		t.Fatal("the metrics tracker never checked the node height")
	}

	stopDone := make(chan error, 1)
	go func() { stopDone <- ci.Stop(ctx) }()
	require.Never(t, func() bool { return len(stopDone) > 0 || idx.closes.Load() > 0 }, lifecycleNever, lifecycleTick,
		"Stop returned or closed the indexer while the tracker was reading")
	close(idx.nodeGate)

	require.NoError(t, <-stopDone)
	require.EqualValues(t, 1, idx.closes.Load())
	require.EqualValues(t, 0, idx.afterClose.Load(), "heights were read after Close")
}

// TestCallerCancelDuringStartWithoutStopLeavesStopped: when the caller's
// context ends while the factory runs and nobody calls Stop, the chain does
// not stay in Starting. The indexer the factory built is closed once and a
// later Start succeeds.
func TestCallerCancelDuringStartWithoutStopLeavesStopped(t *testing.T) {
	first, second := newLifecycleIndexer(), newLifecycleIndexer()
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	factory := func(context.Context, *ChainConfig) (Indexer, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return first, nil
		}
		return second, nil
	}
	ci := NewChainInstance(testChainConfig("caller-cancel"), factory, zap.NewNop())

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	startErr := make(chan error, 1)
	go func() { startErr <- ci.Start(ctx) }()
	<-entered
	require.Equal(t, StatusStarting, ci.Status())

	cancel() // the caller's context ends; Stop is never called
	close(release)

	require.ErrorIs(t, <-startErr, ErrChainStopped)
	require.Equal(t, StatusStopped, ci.Status(), "the chain stayed in Starting")
	require.Nil(t, ci.runningIndexer())
	require.EqualValues(t, 1, first.closes.Load(), "the indexer the factory built is closed once")
	require.EqualValues(t, 0, first.runs.Load())

	require.NoError(t, ci.Start(t.Context()))
	require.Equal(t, StatusSyncing, ci.Status())
	stopCtx, stopCancel := context.WithTimeout(t.Context(), lifecycleWithin)
	defer stopCancel()
	require.NoError(t, ci.Stop(stopCtx))
	require.EqualValues(t, 1, second.closes.Load())
}
