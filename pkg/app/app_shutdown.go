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
type releaseStep struct {
	name string
	do   func(ctx context.Context)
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
		{stepExecutionFeed, func(context.Context) {
			if a.executionFeed != nil {
				a.executionFeed.Stop()
			}
		}},
		{stepManagedFeed, func(context.Context) {
			if a.managedFeed != nil {
				a.managedFeed.Stop()
			}
		}},
		{stepNotifications, func(ctx context.Context) {
			if a.notificationService != nil {
				if err := a.notificationService.Stop(ctx); err != nil {
					a.logger.Error("Failed to stop notification service gracefully", zap.Error(err))
				}
				a.logger.Info("Notification service stopped")
			}
		}},
		{stepAPIServer, func(ctx context.Context) {
			if a.apiServer != nil {
				if err := a.apiServer.Stop(ctx); err != nil {
					a.logger.Error("Failed to stop API server gracefully", zap.Error(err))
				}
			}
		}},
		{stepRPCProxy, func(context.Context) {
			if a.rpcProxy != nil {
				if err := a.rpcProxy.Stop(); err != nil {
					a.logger.Error("Failed to stop RPC Proxy gracefully", zap.Error(err))
				}
				a.logger.Info("RPC Proxy stopped")
			}
		}},
		{stepVerifier, func(context.Context) {
			if a.contractVerifier != nil {
				if err := a.contractVerifier.Close(); err != nil {
					a.logger.Error("Failed to close contract verifier", zap.Error(err))
				}
				a.logger.Info("Contract verifier stopped")
			}
		}},
		{stepMultichain, func(ctx context.Context) {
			if a.multichainManager != nil {
				if err := a.multichainManager.Stop(ctx); err != nil {
					a.logger.Error("Failed to stop multi-chain manager gracefully", zap.Error(err))
				}
				a.logger.Info("Multi-chain manager stopped")
			}
		}},
		{stepOrderBook, func(context.Context) { a.closeOrderBook() }},
		{stepOperations, func(context.Context) { a.closeOperations() }},
		{stepDetach, func(context.Context) {
			records.Detach(a.storage)
			fetch.DetachProgress(a.storage)
		}},
		{stepFetcher, func(context.Context) {
			if a.fetcher != nil {
				a.fetcher.Close()
			}
		}},
		{stepEventBus, func(context.Context) {
			if a.eventBus != nil {
				a.eventBus.Stop()
			}
		}},
		{stepStorage, func(context.Context) {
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
		{stepNodeFeed, func(context.Context) {
			if a.nodeFeed != nil {
				a.nodeFeed.Close()
			}
		}},
		{stepClient, func(context.Context) {
			if a.client != nil {
				a.client.Close()
			}
		}},
		{stepRPCArchive, func(context.Context) { a.stopRPCArchive() }},
		{stepEraSource, func(context.Context) { a.closeEraSource() }},
	}
}

// runReleaseSteps runs releaseSteps in order under a context bounded by
// timeout.
func (a *App) runReleaseSteps(timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for _, step := range a.releaseSteps() {
		step.do(ctx)
	}
}

// Shutdown gracefully shuts down all application components
func (a *App) Shutdown() {
	a.logger.Info("Shutting down application components...")
	a.runReleaseSteps(constants.DefaultShutdownTimeout)

	// Log final statistics
	if a.multichainManager != nil {
		// Multi-chain mode: log stats for each chain
		metrics := a.multichainManager.GetMetrics()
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
