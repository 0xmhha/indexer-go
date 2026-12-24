package multichain

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"go.uber.org/zap"
)

// ChainInstance represents a single blockchain connection with all its components.
type ChainInstance struct {
	// Configuration
	Config *ChainConfig

	// Indexer is the chain's pipeline and storage while it runs (nil
	// before Start and after Stop).
	Indexer Indexer
	factory IndexerFactory

	// State
	status       ChainStatus
	statusMu     sync.RWMutex
	registeredAt time.Time  // When the chain was registered
	startedAt    *time.Time // When the chain was started (nil if never started)
	lastError    error
	lastErrorAt  *time.Time
	// restartSuppressed keeps the manager from restarting the chain after a
	// failure its FailurePolicy marked as not retryable.
	restartSuppressed bool
	onFailure         FailurePolicy

	// Metrics (atomic for concurrent access)
	blocksIndexed       atomic.Uint64
	transactionsIndexed atomic.Uint64
	logsIndexed         atomic.Uint64
	rpcCalls            atomic.Uint64
	rpcErrors           atomic.Uint64

	// Control. cancelFunc and starting are guarded by statusMu.
	cancelFunc context.CancelFunc
	// starting is open while Start builds the indexer; Start, its owner,
	// closes it.
	starting  chan struct{}
	runningWg sync.WaitGroup
	logger    *zap.Logger
}

// NewChainInstance creates a new chain instance with the given configuration.
func NewChainInstance(cfg *ChainConfig, factory IndexerFactory, logger *zap.Logger) *ChainInstance {
	return &ChainInstance{
		Config:       cfg,
		factory:      factory,
		status:       StatusRegistered,
		registeredAt: time.Now(),
		logger:       logger.With(zap.String("chain", cfg.ID)),
	}
}

// Start initializes and starts the chain instance.
//
// Lock order: statusMu is the only lock; nothing is called under it that
// takes another. A cancelled start never sets Stopped while a Stop runs.
//
// A Stop that arrives while the factory still builds the indexer cancels the
// start: Start closes what the factory built, leaves the chain stopped and
// returns ErrChainStopped.
func (ci *ChainInstance) Start(ctx context.Context) error {
	ci.statusMu.Lock()
	if ci.status != StatusRegistered && ci.status != StatusStopped && ci.status != StatusError {
		ci.statusMu.Unlock()
		return ErrChainAlreadyRunning
	}
	ci.setStatusLocked(StatusStarting)
	// An explicit start is the operator's decision to retry.
	ci.restartSuppressed = false
	if ci.factory == nil {
		ci.statusMu.Unlock()
		ci.fail(context.Background(), ErrIndexerRequired)
		return ErrIndexerRequired
	}

	// Create instance-specific context. Stop reads cancelFunc and starting
	// under the same lock that moves the status out of Starting.
	runCtx, cancel := context.WithCancel(ctx)
	ci.cancelFunc = cancel
	starting := make(chan struct{})
	ci.starting = starting
	ci.statusMu.Unlock()
	defer close(starting) // the owner closes it: Stop only waits on it

	ci.logger.Info("starting chain instance",
		zap.String("rpc", urlredact.URL(ci.Config.RPCEndpoint)),
		zap.Uint64("chainId", ci.Config.ChainID),
	)

	idx, err := ci.factory(runCtx, ci.Config)
	if err != nil {
		err = NewChainError(ci.Config.ID, ErrSourceInitFailed, err)
		ci.statusMu.Lock()
		if runCtx.Err() != nil || ci.status != StatusStarting || ci.starting != starting {
			// The start was cancelled or taken over while the factory ran:
			// the failure belongs to a start nobody waits for. Same rule as
			// for a factory that succeeds late. The error is only logged, so a
			// real factory failure that coincides with a cancel is not lost.
			ci.logger.Warn("chain start failed after it was cancelled", zap.Error(urlredact.Error(err)))
			if ci.status == StatusStarting && ci.starting == starting {
				ci.setStatusLocked(StatusStopped)
			}
			ci.statusMu.Unlock()
			cancel()
			return ci.finishStoppedStart(nil)
		}
		// Decide and record under one lock, so a Stop cannot slip in between.
		ci.setErrorLocked(err)
		ci.statusMu.Unlock()
		cancel()
		ci.notifyFailure(err)
		return err
	}

	ci.statusMu.Lock()
	if runCtx.Err() != nil || ci.status == StatusStopping {
		// The start was cancelled while the factory ran. A Stop in progress
		// owns the status change and sets Stopped when it ends; setting it
		// here would let a new Start in while that Stop still waits.
		// Without a Stop (the caller's ctx ended) nobody else will leave
		// Starting, unless a newer Start has already replaced this one.
		if ci.status == StatusStarting && ci.starting == starting {
			ci.setStatusLocked(StatusStopped)
		}
		ci.statusMu.Unlock()
		cancel()
		return ci.finishStoppedStart(idx)
	}
	now := time.Now()
	ci.Indexer = idx
	ci.startedAt = &now
	ci.setStatusLocked(StatusSyncing)
	// Add before the lock is released so Stop's Wait sees the goroutine.
	ci.runningWg.Add(1)
	ci.statusMu.Unlock()

	// Index in the background
	go ci.run(runCtx, idx)

	ci.logger.Info("chain instance started successfully")

	return nil
}

// finishStoppedStart ends a start that was cancelled or superseded: it closes
// idx (nil when the factory built none). It does not touch the status; Stop
// owns it. The failure of such a start is logged but not reported to the
// failure policy.
func (ci *ChainInstance) finishStoppedStart(idx Indexer) error {
	if idx != nil {
		idx.Close()
	}
	ci.logger.Info("chain instance stopped while starting")
	return ErrChainStopped
}

// Stop gracefully stops the chain instance.
func (ci *ChainInstance) Stop(ctx context.Context) error {
	ci.statusMu.Lock()
	if ci.status == StatusStopped || ci.status == StatusStopping {
		ci.statusMu.Unlock()
		return nil
	}
	ci.setStatusLocked(StatusStopping)
	cancel, starting := ci.cancelFunc, ci.starting
	ci.statusMu.Unlock()

	ci.logger.Info("stopping chain instance")

	// Cancel the context to signal all goroutines
	if cancel != nil {
		cancel()
	}

	// A start in progress notices the stop when its factory returns and
	// closes what the factory built; wait for it before joining the run.
	if starting != nil {
		select {
		case <-starting:
		case <-ctx.Done():
			// Do not return: the start may already have handed its indexer to
			// the run goroutine. Take it below and close it once the run ends.
			// If the start has not assigned it yet, it sees its cancelled
			// runCtx under statusMu and closes the indexer itself, so exactly
			// one side owns it. The late start leaves the status alone.
			ci.logger.Warn("chain instance stop timed out waiting for its start to end")
		}
	}

	// Wait for goroutines to finish with timeout
	done := make(chan struct{})
	go func() {
		ci.runningWg.Wait()
		close(done)
	}()

	// Release the chain's storage and connections once its pipeline has
	// stopped; closing them under a running pipeline would fail its writes.
	ci.statusMu.Lock()
	idx := ci.Indexer
	ci.Indexer = nil
	ci.statusMu.Unlock()
	select {
	case <-done:
		ci.logger.Info("chain instance stopped gracefully")
		if idx != nil {
			idx.Close()
		}
	case <-ctx.Done():
		ci.logger.Warn("chain instance stop timed out; closing it when its pipeline stops")
		if idx != nil {
			go func() { <-done; idx.Close() }()
		}
	}

	ci.setStatus(StatusStopped)
	return nil
}

// IndexedHeight returns the chain's latest indexed block, if it is running
// and has indexed one.
func (ci *ChainInstance) IndexedHeight(ctx context.Context) (uint64, bool) {
	idx := ci.runningIndexer()
	if idx == nil {
		return 0, false
	}
	h, err := idx.IndexedHeight(ctx)
	return h, err == nil
}

// Store returns the chain's store and event bus while it runs.
func (ci *ChainInstance) Store() (port.QueryStore, *events.EventBus, bool) {
	idx := ci.runningIndexer()
	if idx == nil {
		return nil, nil, false
	}
	return idx.Store(), idx.EventBus(), true
}

// runningIndexer returns the chain's indexer while it runs, else nil.
func (ci *ChainInstance) runningIndexer() Indexer {
	ci.statusMu.RLock()
	defer ci.statusMu.RUnlock()
	return ci.Indexer
}

// Status returns the current status of the chain instance.
func (ci *ChainInstance) Status() ChainStatus {
	ci.statusMu.RLock()
	defer ci.statusMu.RUnlock()
	return ci.status
}

// RegisteredAt returns the time when the chain was registered.
func (ci *ChainInstance) RegisteredAt() time.Time {
	return ci.registeredAt
}

// Info returns the chain info.
func (ci *ChainInstance) Info() *ChainInfo {
	ci.statusMu.RLock()
	defer ci.statusMu.RUnlock()

	return &ChainInfo{
		ID:          ci.Config.ID,
		Name:        ci.Config.Name,
		ChainID:     ci.Config.ChainID,
		RPCEndpoint: ci.Config.RPCEndpoint,
		WSEndpoint:  ci.Config.WSEndpoint,
		AdapterType: ci.Config.AdapterType,
		Status:      ci.status,
		StartHeight: ci.Config.StartHeight,
		CreatedAt:   ci.registeredAt,
		StartedAt:   ci.startedAt,
	}
}

// HealthCheck performs a health check on the chain instance.
func (ci *ChainInstance) HealthCheck(ctx context.Context) *HealthStatus {
	return ci.healthCheck(ctx, 0)
}

func (ci *ChainInstance) healthCheck(ctx context.Context, maxAge time.Duration) *HealthStatus {
	status := &HealthStatus{
		ChainID:   ci.Config.ID,
		Status:    ci.Status(),
		CheckedAt: time.Now(),
	}

	ci.statusMu.RLock()
	startedAt := ci.startedAt
	ci.statusMu.RUnlock()
	if startedAt != nil {
		status.Uptime = time.Since(*startedAt)
	}

	// Check if we can get the latest block
	if idx := ci.runningIndexer(); idx != nil {
		start := time.Now()
		var latestHeight uint64
		var err error
		if observer, ok := idx.(NodeHeightObserver); ok {
			latestHeight, status.RPCLatency, err = observer.ObserveNodeHeight(ctx, maxAge)
		} else {
			latestHeight, err = idx.NodeHeight(ctx)
			status.RPCLatency = time.Since(start)
		}

		if err != nil {
			status.IsHealthy = false
			status.LastError = urlredact.Error(err).Error()
			now := time.Now()
			status.LastErrorTime = &now
		} else {
			status.LatestHeight = latestHeight

			if indexedHeight, err := idx.IndexedHeight(ctx); err == nil {
				status.IndexedHeight = indexedHeight
				if latestHeight > indexedHeight {
					status.SyncLag = latestHeight - indexedHeight
				}
			}

			// Consider healthy if sync lag is reasonable and RPC is responsive
			status.IsHealthy = status.SyncLag < 100 && status.RPCLatency < 10*time.Second
		}
	}

	// Capture last error
	ci.statusMu.RLock()
	if ci.lastError != nil {
		status.LastError = urlredact.Error(ci.lastError).Error()
		status.LastErrorTime = ci.lastErrorAt
	}
	status.RestartSuppressed = ci.restartSuppressed
	ci.statusMu.RUnlock()

	return status
}

// GetMetrics returns the current metrics for the chain.
func (ci *ChainInstance) GetMetrics() *ChainMetrics {
	return &ChainMetrics{
		ChainID:             ci.Config.ID,
		BlocksIndexed:       ci.blocksIndexed.Load(),
		TransactionsIndexed: ci.transactionsIndexed.Load(),
		LogsIndexed:         ci.logsIndexed.Load(),
		RPCCalls:            ci.rpcCalls.Load(),
		RPCErrors:           ci.rpcErrors.Load(),
	}
}

// run indexes the chain until it stops, tracking metrics from its events.
func (ci *ChainInstance) run(ctx context.Context, idx Indexer) {
	defer ci.runningWg.Done()
	ci.logger.Info("indexer started")

	if bus := idx.EventBus(); bus != nil {
		subID := events.SubscriptionID("chain-" + ci.Config.ID + "-metrics")
		sub := bus.Subscribe(subID,
			[]events.EventType{events.EventTypeBlock, events.EventTypeTransaction, events.EventTypeLog},
			nil, 100)
		// The tracker reads the indexer's heights: join it before run
		// returns, so Stop closes the indexer only after it has ended.
		trackCtx, stopTracker := context.WithCancel(ctx)
		var tracker sync.WaitGroup
		tracker.Go(func() { ci.trackMetrics(trackCtx, sub) })
		defer func() {
			stopTracker()
			tracker.Wait()
			bus.Unsubscribe(subID)
		}()
	}

	if err := idx.Run(ctx); err != nil && ctx.Err() == nil {
		ci.logger.Error("indexer error", zap.Error(urlredact.Error(err)))
		ci.fail(ctx, err)
	}
	ci.logger.Info("indexer stopped")
}

// trackMetrics tracks block/tx/log counts from events.
func (ci *ChainInstance) trackMetrics(ctx context.Context, sub *events.Subscription) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-sub.Channel:
			if !ok {
				return
			}
			switch event.Type() {
			case events.EventTypeBlock:
				ci.blocksIndexed.Add(1)
				// Check if we've caught up
				if ci.Status() == StatusSyncing {
					if health := ci.healthCheck(ctx, time.Second); health.IsHealthy && health.SyncLag < 10 && ctx.Err() == nil {
						ci.statusMu.Lock()
						if ci.status == StatusSyncing {
							ci.setStatusLocked(StatusActive)
						}
						ci.statusMu.Unlock()
					}
				}
			case events.EventTypeTransaction:
				ci.transactionsIndexed.Add(1)
			case events.EventTypeLog:
				ci.logsIndexed.Add(1)
			}
		}
	}
}

// setStatus sets the chain status (thread-safe).
func (ci *ChainInstance) setStatus(status ChainStatus) {
	ci.statusMu.Lock()
	defer ci.statusMu.Unlock()
	ci.setStatusLocked(status)
}

// setStatusLocked sets the chain status (must hold lock).
func (ci *ChainInstance) setStatusLocked(status ChainStatus) {
	if ci.status != status {
		ci.logger.Info("status changed",
			zap.String("from", string(ci.status)),
			zap.String("to", string(status)),
		)
		ci.status = status
	}
}

// fail records err and asks the failure policy whether a restart may follow.
// ctx is the context of the run that failed. A chain that Stop has claimed or
// finished keeps its status, and so does a chain whose failing run was already
// cancelled: Stop cancels a run before it writes Stopped, so a cancelled run
// belongs to an old generation and a newer start may own the status by now.
// Such failures are dropped and the policy is not asked.
func (ci *ChainInstance) fail(ctx context.Context, err error) {
	ci.statusMu.Lock()
	if ctx.Err() != nil || ci.status == StatusStopping || ci.status == StatusStopped {
		ci.statusMu.Unlock()
		return
	}
	ci.setErrorLocked(err)
	ci.statusMu.Unlock()
	ci.notifyFailure(err)
}

// notifyFailure asks the failure policy, without holding the status lock,
// whether err forbids an automatic restart.
func (ci *ChainInstance) notifyFailure(err error) {
	if ci.onFailure == nil || !ci.onFailure(ci.Config.ID, err) {
		return
	}
	ci.statusMu.Lock()
	ci.restartSuppressed = true
	ci.statusMu.Unlock()
	ci.logger.Error("automatic restart suppressed", zap.Error(urlredact.Error(err)))
}

// RestartSuppressed reports whether the last failure forbids an automatic restart.
func (ci *ChainInstance) RestartSuppressed() bool {
	ci.statusMu.RLock()
	defer ci.statusMu.RUnlock()
	return ci.restartSuppressed
}

// setError sets the error state.
func (ci *ChainInstance) setError(err error) {
	ci.statusMu.Lock()
	defer ci.statusMu.Unlock()
	ci.setErrorLocked(err)
}

// setErrorLocked sets the error state (must hold lock).
func (ci *ChainInstance) setErrorLocked(err error) {
	ci.lastError = err
	now := time.Now()
	ci.lastErrorAt = &now
	ci.status = StatusError
}
