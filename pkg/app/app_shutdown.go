package app

import (
	"context"
	"errors"
	"time"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	"go.uber.org/zap"
)

// releaseStep is one named step of releasing the App's resources.
// opened reports whether the step has something to release.
type releaseStep struct {
	name   string
	opened func() bool
	do     func(ctx context.Context)
}

// Names of the release steps, in the order releaseSteps runs them.
const (
	stepExecutionFeed = "execution_feed"
	stepManagedFeed   = "managed_feed"
	stepNotifications = "notifications"
	stepAPIServer     = "api_server"
	stepRPCProxy      = "rpc_proxy"
	stepVerifier      = "contract_verifier"
	stepMultichain    = "multichain"
	stepOrderBook     = "orderbook"
	stepOperations    = "operations"
	stepDetach        = "detach"
	stepFetcher       = "fetcher"
	stepEventBus      = "eventbus"
	stepStorage       = "storage"
	stepNodeFeed      = "node_feed"
	stepClient        = "client"
	stepRPCArchive    = "rpc_archive"
	stepEraSource     = "era_source"
)

// releaseSteps returns the steps that release the App's resources, in the
// order Shutdown and closeAfterFailedStart run them. A step whose resource
// was never opened does nothing, so a failed start runs the same list.
//
// The fetcher is joined (writer and outbox relay) before the event bus
// stops, so no producer enqueues after the bus begins shutdown; storage
// closes after both.
func (a *App) releaseSteps() []releaseStep {
	return []releaseStep{
		{stepExecutionFeed, func() bool { return a.executionFeed != nil }, func(context.Context) {
			if a.executionFeed != nil {
				a.executionFeed.Stop()
			}
		}},
		{stepManagedFeed, func() bool { return a.managedFeed != nil }, func(context.Context) {
			if a.managedFeed != nil {
				a.managedFeed.Stop()
			}
		}},
		{stepNotifications, func() bool { return a.notificationService != nil }, func(ctx context.Context) {
			if a.notificationService != nil {
				if err := a.notificationService.Stop(ctx); err != nil {
					a.logger.Error("Failed to stop notification service gracefully", zap.Error(err))
				}
				a.logger.Info("Notification service stopped")
			}
		}},
		{stepAPIServer, func() bool { return a.apiServer != nil }, func(ctx context.Context) {
			if a.apiServer != nil {
				if err := a.apiServer.Stop(ctx); err != nil {
					a.logger.Error("Failed to stop API server gracefully", zap.Error(err))
				}
			}
		}},
		{stepRPCProxy, func() bool { return a.rpcProxy != nil }, func(context.Context) {
			if a.rpcProxy != nil {
				if err := a.rpcProxy.Stop(); err != nil {
					a.logger.Error("Failed to stop RPC Proxy gracefully", zap.Error(err))
				}
				a.logger.Info("RPC Proxy stopped")
			}
		}},
		{stepVerifier, func() bool { return a.contractVerifier != nil }, func(context.Context) {
			if a.contractVerifier != nil {
				if err := a.contractVerifier.Close(); err != nil {
					a.logger.Error("Failed to close contract verifier", zap.Error(err))
				}
				a.logger.Info("Contract verifier stopped")
			}
		}},
		{stepMultichain, func() bool { return a.multichain != nil }, func(ctx context.Context) {
			if a.multichain != nil {
				if err := a.multichain.manager.Stop(ctx); err != nil {
					a.logger.Error("Failed to stop multi-chain manager gracefully", zap.Error(err))
				}
				a.logger.Info("Multi-chain manager stopped")
			}
		}},
		{stepOrderBook, func() bool { return a.orderBook != nil }, func(context.Context) { a.closeOrderBook() }},
		{stepOperations, func() bool { return a.statsDetach != nil || a.ownObservation || a.opsMonitor != nil }, func(context.Context) { a.closeOperations() }},
		{stepDetach, func() bool { return a.storage != nil }, func(context.Context) {
			records.Detach(a.storage)
			fetch.DetachProgress(a.storage)
		}},
		{stepFetcher, func() bool { return a.fetcher != nil }, func(context.Context) {
			if a.fetcher != nil {
				a.fetcher.Close()
			}
		}},
		{stepEventBus, func() bool { return a.eventBus != nil }, func(context.Context) {
			if a.eventBus != nil {
				a.eventBus.Stop()
			}
		}},
		{stepStorage, func() bool { return a.storage != nil }, func(context.Context) {
			if a.storage == nil {
				return
			}
			// Read the final height before closing.
			finalHeight, err := a.storage.GetLatestHeight(context.Background())
			if err == nil {
				a.logger.Info("Final statistics", zap.Uint64("latest_height", finalHeight))
			} else if !errors.Is(err, port.ErrNotFound) {
				a.logger.Warn("Failed to read final indexed height", zap.Error(err))
			}
			if err := a.storage.Close(); err != nil {
				a.logger.Error("Failed to close storage", zap.Error(err))
			}
		}},
		{stepNodeFeed, func() bool { return a.nodeFeed != nil }, func(context.Context) {
			if a.nodeFeed != nil {
				a.nodeFeed.Close()
			}
		}},
		{stepClient, func() bool { return a.client != nil }, func(context.Context) {
			if a.client != nil {
				a.client.Close()
			}
		}},
		{stepRPCArchive, func() bool { return a.rpcEndpoint != nil || a.rpcRecorder != nil }, func(context.Context) { a.stopRPCArchive() }},
		{stepEraSource, func() bool { return a.eraSource != nil }, func(context.Context) { a.closeEraSource() }},
	}
}

// runReleaseSteps runs releaseSteps in order under a context bounded by
// timeout. The release trace, if any, receives each step that has
// something to release before it runs.
func (a *App) runReleaseSteps(timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for _, step := range a.releaseSteps() {
		if a.releaseTrace != nil && step.opened() {
			a.releaseTrace(step.name)
		}
		step.do(ctx)
	}
}

// Shutdown gracefully shuts down all application components
func (a *App) Shutdown() {
	a.logger.Info("Shutting down application components...")
	a.runReleaseSteps(constants.DefaultShutdownTimeout)

	// Log final statistics
	if a.multichain != nil {
		// Multi-chain mode: log stats for each chain
		metrics := a.multichain.manager.GetMetrics()
		for chainID, m := range metrics {
			a.logger.Info("Chain statistics",
				zap.String("chainId", chainID),
				zap.Uint64("blocksIndexed", m.BlocksIndexed),
				zap.Uint64("txsIndexed", m.TransactionsIndexed),
				zap.Uint64("logsIndexed", m.LogsIndexed),
			)
		}
	}

	a.logger.Info("Application stopped")
}

// failedStartReleaseTimeout bounds closeAfterFailedStart's release steps.
const failedStartReleaseTimeout = 10 * time.Second

// closeAfterFailedStart releases the resources NewApp opened before failing,
// in the order Shutdown releases them.
func (a *App) closeAfterFailedStart() {
	a.runReleaseSteps(failedStartReleaseTimeout)
}

// closeEraSource closes the era1 archives.
func (a *App) closeEraSource() {
	if a.eraSource != nil {
		_ = a.eraSource.Close()
		a.eraSource = nil
	}
}
