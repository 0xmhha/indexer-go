package app

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	sourcerpc "github.com/0xmhha/indexer-go/pkg/source/rpc"
	"go.uber.org/zap"
)

// Run starts the application and blocks until context is cancelled
func (a *App) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	a.haltMu.Lock()
	a.haltRun = cancel
	a.haltMu.Unlock()
	var monitor sync.WaitGroup
	if a.ownObservation && a.observation != nil {
		monitor.Go(func() {
			if err := a.observation.Run(ctx); err != nil {
				a.logger.Warn("Observation worker unavailable; indexing authority is unchanged")
			}
		})
	}
	if a.opsMonitor != nil {
		monitor.Add(1)
		go func() {
			defer monitor.Done()
			_ = a.opsMonitor.Run(ctx)
		}()
	}
	err := a.run(ctx)
	cause := context.Cause(ctx)
	cancel(nil)
	monitor.Wait()
	var h *opsguard.HaltError
	if errors.As(cause, &h) {
		return h
	}
	a.latchFailure("", err)
	return err
}

// run indexes until ctx ends.
func (a *App) run(ctx context.Context) error {
	a.logger.Info("Starting indexing...")

	// Start notification service if enabled. An API process only serves
	// the notification API: the indexing process delivers.
	if a.notificationService != nil && a.config.NodeRole() != config.RoleAPI {
		if err := a.notificationService.Start(ctx); err != nil {
			return fmt.Errorf("failed to start notification service: %w", err)
		}
		a.logger.Info("Notification service started")
	}

	return a.selectRuntime().Run(ctx)
}

// appRuntime is what a run of the App runs once it has started its
// notifications: the mode's long-running work. Run blocks until ctx ends or
// the work fails.
type appRuntime interface {
	Run(ctx context.Context) error
	Stop()
}

// selectRuntime returns the runtime of the App's mode. The order of the
// cases is the mode priority: multichain, the execution feed, an API node
// (a change stream relay, or no fetcher), the managed feed, then the
// fetcher's ingest loop. Another order gives a process another role.
func (a *App) selectRuntime() appRuntime {
	switch {
	case a.multichain != nil:
		return newMultiChainRuntime(a.multichain.manager, a.logger)
	case a.executionFeed != nil:
		return a.executionFeed
	case a.apiNode != nil || a.fetcher == nil:
		if a.apiNode != nil {
			return a.apiNode
		}
		return newAPINodeRuntime(nil, a.logger)
	case a.managedFeed != nil:
		return a.managedFeed
	default:
		return a.ingest()
	}
}

// ingest returns the ingest loop of the App's fetcher.
func (a *App) ingest() *ingestRuntime {
	return newIngestRuntime(a.fetcher, a.config, a.logger, a.enableGapMode)
}

// ingestRuntime is the run of a single-chain indexing process without a
// feed: the fetcher's live loop, or gap recovery.
type ingestRuntime struct {
	fetcher     *fetch.Fetcher
	config      *config.Config
	logger      *zap.Logger
	gapRecovery bool
}

// newIngestRuntime returns the ingest loop of fetcher; gapRecovery runs
// gap recovery instead of the live loop.
func newIngestRuntime(fetcher *fetch.Fetcher, cfg *config.Config, logger *zap.Logger, gapRecovery bool) *ingestRuntime {
	return &ingestRuntime{fetcher: fetcher, config: cfg, logger: logger, gapRecovery: gapRecovery}
}

// Run delivers the events committed before this start, then indexes until
// ctx ends.
func (r *ingestRuntime) Run(ctx context.Context) error {
	// Single-chain mode (legacy)
	// Deliver the events committed before this start first.
	r.fetcher.StartRelay()
	// Rows an older build stored are filled beside either loop.
	defer r.fetcher.StartColumnFill(ctx)()
	if r.gapRecovery {
		if r.config.DeclaredMode() {
			return errors.New("--gap-recovery reads whole blocks: it does not apply to indexer.mode declared")
		}
		r.logger.Info("Starting with gap recovery enabled")
		return r.fetcher.RunWithGapRecovery(ctx)
	}

	r.followHeads(ctx)
	r.logger.Info("Starting normal indexing mode")
	return r.fetcher.Run(ctx)
}

// Stop does nothing: Run returns when its context ends, and the App's
// release steps close the fetcher (stepFetcher).
func (r *ingestRuntime) Stop() {}

// followHeads subscribes to newHeads (rpc.ws_endpoint) for the live loop
// until ctx ends.
func (r *ingestRuntime) followHeads(ctx context.Context) {
	if ws := r.config.RPC.WSEndpoint; ws != "" {
		r.fetcher.SetHeadNotifier(sourcerpc.SubscribeHeads(ctx, ws, r.logger))
		r.logger.Info("Following newHeads", zap.String("endpoint", urlredact.URL(ws)))
	}
}
