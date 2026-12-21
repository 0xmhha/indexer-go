package app

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/internal/urlredact"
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

	// Multi-chain mode
	if a.multichainManager != nil {
		a.logger.Info("Starting multi-chain manager")
		if err := a.multichainManager.Start(ctx); err != nil {
			return fmt.Errorf("failed to start multi-chain manager: %w", err)
		}

		// Block until context is cancelled
		<-ctx.Done()
		return ctx.Err()
	}

	if a.executionFeed != nil {
		return a.executionFeed.Run(ctx)
	}
	if a.streamRelay != nil || a.fetcher == nil {
		return a.runAPINode(ctx)
	}

	if a.managedFeed != nil {
		return a.managedFeed.Run(ctx)
	}

	// Single-chain mode (legacy)
	// Deliver the events committed before this start first.
	a.fetcher.StartRelay()
	if a.enableGapMode {
		if a.config.DeclaredMode() {
			return errors.New("--gap-recovery reads whole blocks: it does not apply to indexer.mode declared")
		}
		a.logger.Info("Starting with gap recovery enabled")
		return a.fetcher.RunWithGapRecovery(ctx)
	}

	a.followHeads(ctx)
	a.logger.Info("Starting normal indexing mode")
	return a.fetcher.Run(ctx)
}

// followHeads subscribes to newHeads (rpc.ws_endpoint) for the live loop
// until ctx ends.
func (a *App) followHeads(ctx context.Context) {
	if ws := a.config.RPC.WSEndpoint; ws != "" {
		a.fetcher.SetHeadNotifier(sourcerpc.SubscribeHeads(ctx, ws, a.logger))
		a.logger.Info("Following newHeads", zap.String("endpoint", urlredact.URL(ws)))
	}
}
