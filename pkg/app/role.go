package app

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/stream"
)

// Roles (node.role, refactoring plan R4-1). One process indexes a database
// (ingest, or all, which also serves the API); any number of API processes
// (api) serve it. An API process opens the database read-only, indexes
// nothing and runs nothing that writes. Its event bus, which feeds GraphQL
// subscriptions, receives the change stream from the outbox the indexing
// process writes: a relay reads it as this node's group, keeping its
// position in memory (stream.OutboxBusConfig.Ephemeral), so it starts at
// the newest entry; subscribers that need earlier events resume from a
// sequence (fromSequence), which reads the outbox.

// apiNodeSteps start the parts of an API process: the database (read-only),
// the event bus fed from the change stream, and the node client, used by
// the RPC proxy, genesis balance lookups and token metadata lookups.
func (a *App) apiNodeSteps() []bootstrapStep {
	return []bootstrapStep{
		{bootMode, func(context.Context) error {
			a.logger.Info("Single-chain mode", zap.String("role", config.RoleAPI))
			if a.config.Verifier.Enabled {
				a.logger.Warn("verifier.enabled is ignored by an API process: contract verification stores its results")
			}
			return nil
		}},
		{bootStorage, a.initStorageOnly},
		{bootEventBus, func(context.Context) error { a.initEventBus(); return nil }},
		// The notification API (settings, history): the service is not
		// started here, the indexing process delivers and reloads the
		// settings.
		{bootNotifications, func(context.Context) error {
			if err := a.initNotificationService(); err != nil {
				return fmt.Errorf("failed to initialize notification service: %w", err)
			}
			return nil
		}},
		{bootClient, func(context.Context) error { return a.initClient() }},
		{bootConnection, a.testConnection},
		{bootKnownTokens, func(context.Context) error { return a.configureKnownTokens() }},
		{bootGenesisResolver, func(context.Context) error {
			if g, ok := a.storage.(storage.GenesisBalanceConfigurer); ok {
				g.SetGenesisBalanceResolver(a.client)
			}
			return nil
		}},
		{bootChangeStream, a.initChangeStream},
	}
}

// initChangeStream gives the API process the runtime that relays the
// change stream into its event bus. Without an outbox the process serves
// the API with no events for its subscriptions.
func (a *App) initChangeStream(ctx context.Context) error {
	ob, ok := a.storage.(port.Outbox)
	if !ok || !a.config.EventBus.Outbox || a.eventBus == nil {
		a.logger.Warn("No change stream: GraphQL subscriptions of this API process receive no events (eventbus.outbox)")
		return nil
	}
	bus := stream.NewOutboxBus(ob, stream.OutboxBusConfig{Ephemeral: true, Poll: a.streamPoll()}, a.logger)
	relay := stream.NewRelay(bus, a.config.Node.ID, a.eventBus.Publish, a.logger)
	a.apiNode = newAPINodeRuntime(relay, a.logger)
	if _, err := bus.Join(ctx, relay.Group(), stream.StartLatest); err != nil {
		return err
	}
	a.logger.Info("API process: serving the database another process indexes",
		storeLocation(&a.config.Database), zap.String("stream_group", relay.Group()))
	return nil
}

// streamPoll is how often an API process looks for new outbox entries: the
// indexing process cannot wake it, so it polls at the live loop's interval.
func (a *App) streamPoll() time.Duration {
	if p := a.config.Indexer.PollInterval; p > 0 {
		return p
	}
	return stream.DefaultPoll
}

// apiNodeRuntime is the run of an API process: it relays the change stream
// into the event bus until the run's context ends. Without a relay it only
// waits for the end.
type apiNodeRuntime struct {
	relay  *stream.Relay
	logger *zap.Logger
}

// newAPINodeRuntime returns the runtime of an API process relaying relay,
// which may be nil.
func newAPINodeRuntime(relay *stream.Relay, logger *zap.Logger) *apiNodeRuntime {
	return &apiNodeRuntime{relay: relay, logger: logger}
}

// Run relays the change stream until ctx ends, restarting the relay a
// second after it stops, and returns ctx's error.
func (r *apiNodeRuntime) Run(ctx context.Context) error {
	r.logger.Info("Serving the API", zap.String("role", config.RoleAPI))
	if r.relay == nil {
		<-ctx.Done()
		return ctx.Err()
	}
	for {
		err := r.relay.Run(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.logger.Error("Change stream relay stopped; restarting", zap.Error(err))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Stop does nothing: Run returns when its context ends, and the relay holds
// nothing to release.
func (r *apiNodeRuntime) Stop() {}
