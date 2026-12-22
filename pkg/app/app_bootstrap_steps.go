package app

import (
	"context"
	"fmt"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	"go.uber.org/zap"
)

// Names of the bootstrap steps newApp runs. Each mode runs some of them,
// in the order bootstrap_steps_test.go pins.
const (
	bootOperations         = "operations"
	bootMode               = "mode"
	bootMultiChain         = "multichain"
	bootRPCArchive         = "rpc_archive"
	bootStorage            = "storage"
	bootEventBus           = "event_bus"
	bootNotifications      = "notifications"
	bootClient             = "client"
	bootNotificationChain  = "notification_chain"
	bootConnection         = "connection"
	bootKnownTokens        = "known_tokens"
	bootStorageComplete    = "storage_complete"
	bootFetcher            = "fetcher"
	bootNotificationStream = "notification_stream"
	bootGenesisResolver    = "genesis_resolver"
	bootChangeStream       = "change_stream"
	bootOrderBook          = "order_book"
	bootRecords            = "records"
	bootAttachProgress     = "attach_progress"
	bootAPIServer          = "api_server"
)

// traceBootstrapStep reports that the bootstrap step name starts to the
// App's bootstrap trace, an observation point for tests. Without one
// (production) it does nothing.
func (a *App) traceBootstrapStep(name string) {
	if a.bootstrapTrace != nil {
		a.bootstrapTrace(name)
	}
}

// bootstrapStep is one named step of starting an App. A step reads what the
// steps before it set on the App; the order of a mode's list is therefore
// part of its meaning.
type bootstrapStep struct {
	name string
	run  func(ctx context.Context) error
}

// runBootstrap runs steps in order and stops at the first that fails,
// returning its error. The caller releases what the steps opened.
func (a *App) runBootstrap(ctx context.Context, steps []bootstrapStep) error {
	for _, step := range steps {
		a.traceBootstrapStep(step.name)
		if err := step.run(ctx); err != nil {
			return err
		}
	}
	return nil
}

// bootstrapSteps returns the steps of the App's mode: multichain mode, an
// API process (node.role api) or an indexing process (ingest or all).
// The configuration chooses the mode; no step changes what it chooses by.
func (a *App) bootstrapSteps() []bootstrapStep {
	steps := []bootstrapStep{{bootOperations, func(context.Context) error { return a.initOperations() }}}
	switch {
	case a.config.MultiChainMode():
		// Every chain runs its own pipeline into its own database
		// (<database.path>/chains/<id>, refactoring plan R2-8); this App
		// only manages them and serves their APIs.
		steps = append(steps, a.multiChainSteps()...)
	case a.config.NodeRole() == config.RoleAPI:
		steps = append(steps, a.apiNodeSteps()...)
		steps = append(steps, a.singleChainSteps()...)
	default:
		steps = append(steps, a.ingestSteps()...)
		steps = append(steps, a.singleChainSteps()...)
	}
	return append(steps, bootstrapStep{bootAPIServer, func(context.Context) error {
		if !a.config.API.Enabled {
			return nil
		}
		return a.initAPIServer()
	}})
}

// multiChainSteps create the manager of multichain mode. The chains' own
// Apps start when the manager runs.
func (a *App) multiChainSteps() []bootstrapStep {
	return []bootstrapStep{
		{bootMode, func(context.Context) error {
			a.logger.Info("Multi-chain mode enabled",
				zap.Int("configured_chains", len(a.config.MultiChain.Chains)),
			)
			return nil
		}},
		{bootMultiChain, func(context.Context) error {
			if err := a.initMultiChain(); err != nil {
				return fmt.Errorf("failed to initialize multi-chain manager: %w", err)
			}
			return nil
		}},
	}
}

// ingestSteps start an indexing process: the database, the event bus,
// notifications, the node client, then the fetcher that reads with the
// client's chain profile and publishes to the bus.
func (a *App) ingestSteps() []bootstrapStep {
	return []bootstrapStep{
		{bootMode, func(context.Context) error {
			a.logger.Info("Single-chain mode", zap.String("role", a.config.NodeRole()))
			if a.config.NodeRole() == config.RoleIngest && a.config.Verifier.Enabled {
				a.logger.Warn("verifier.enabled is ignored by an ingest process: it serves no verification API")
			}
			return nil
		}},
		{bootRPCArchive, func(context.Context) error { return a.startRPCArchive() }},
		{bootStorage, a.initStorageOnly},
		{bootEventBus, func(context.Context) error { a.initEventBus(); return nil }},
		{bootNotifications, func(context.Context) error {
			if err := a.initNotificationService(); err != nil {
				return fmt.Errorf("failed to initialize notification service: %w", err)
			}
			return nil
		}},
		{bootClient, func(context.Context) error { return a.initClient() }},
		{bootNotificationChain, func(context.Context) error { a.configureNotificationsForChain(); return nil }},
		{bootConnection, a.testConnection},
		{bootKnownTokens, func(context.Context) error { return a.configureKnownTokens() }},
		{bootStorageComplete, a.completeStorageInit},
		{bootFetcher, a.initFetcher},
		// Notifications consume the change stream (R3-5) when events are
		// recorded in the outbox.
		{bootNotificationStream, func(context.Context) error { return a.streamNotifications() }},
	}
}

// singleChainSteps follow the steps of a single-chain process, an API
// process or an indexing one.
func (a *App) singleChainSteps() []bootstrapStep {
	return []bootstrapStep{
		{bootOrderBook, a.initOrderBook},
		{bootRecords, func(context.Context) error { return a.initRecords() }},
		{bootAttachProgress, func(context.Context) error {
			if a.fetcher != nil {
				// Routes tell "not indexed yet" from "indexing is behind" (fetch.IndexingOf).
				fetch.AttachProgress(a.storage, a.fetcher)
			}
			return nil
		}},
	}
}
