package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/window"
	"go.uber.org/zap"
)

// initMultiChainManager creates the manager of multichain mode. It starts
// every enabled chain with newChainIndexer.
func (a *App) initMultiChainManager() error {
	// The manager fills defaults in place: it gets copies, so the
	// configuration's entries stay as written.
	chainConfigs := slices.Clone(a.config.MultiChain.Chains)
	for i := range chainConfigs {
		cc := &chainConfigs[i]
		cc.Workers = orDefault(cc.Workers, a.config.Indexer.Workers)
		cc.BatchSize = orDefault(cc.BatchSize, a.config.Indexer.ChunkSize)
		cc.RPCTimeout = orDefault(cc.RPCTimeout, a.config.RPC.Timeout)
	}

	managerConfig := &multichain.ManagerConfig{
		Enabled:              true,
		Chains:               chainConfigs,
		HealthCheckInterval:  a.config.MultiChain.HealthCheckInterval,
		MaxUnhealthyDuration: a.config.MultiChain.MaxUnhealthyDuration,
		AutoRestart:          a.config.MultiChain.AutoRestart,
		AutoRestartDelay:     a.config.MultiChain.AutoRestartDelay,
	}

	manager, err := multichain.NewManager(managerConfig, a.newChainIndexer, a.logger)
	if err != nil {
		return fmt.Errorf("failed to create multi-chain manager: %w", err)
	}
	manager.SetFailurePolicy(a.chainFailure)

	a.multichainManager = manager
	a.logger.Info("Multi-chain manager created",
		zap.Int("chains", len(chainConfigs)),
	)

	return nil
}

// orDefault returns v, or def when v is the zero value.
func orDefault[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

// chainDBPath is the database of one chain in multichain mode.
func chainDBPath(root, chainID string) string {
	return filepath.Join(root, "chains", chainID)
}

// chainFeatures returns a chain's feature sections: the shared ones, each
// replaced by the chain's own section where it has one; a chain section
// without enabled keeps the shared enabled. The result is a new map, so
// chains never share or change the shared sections.
func chainFeatures(shared, chain map[string]config.FeatureConfig) map[string]config.FeatureConfig {
	out := make(map[string]config.FeatureConfig, len(shared)+len(chain))
	for name, fc := range shared {
		out[name] = fc
	}
	for name, fc := range chain {
		if fc.Enabled == nil {
			fc.Enabled = shared[name].Enabled
		}
		out[name] = fc
	}
	return out
}

// chainAppConfig returns the configuration of one chain's App: the shared
// settings with the chain's endpoints, database and indexing range. Settings
// that belong to the process (API server, contract verification, RPC
// archives) are off; the manager's App serves the API. Each chain runs its
// own notification service over its own database, so a setting watches
// the chain it was created under (/chains/{id}/).
func (a *App) chainAppConfig(cc *config.ChainConfig) *config.Config {
	cfg := *a.config
	// The root App owns capacity monitoring and the halt latch.
	cfg.Operations = opsguard.Config{}
	cfg.RPC.Endpoint = cc.RPCEndpoint
	if cc.CoalesceReads != nil {
		cfg.RPC.CoalesceReads = *cc.CoalesceReads
	}
	cfg.RPC.WSEndpoint = cc.WSEndpoint
	cfg.RPC.FallbackEndpoints = cc.FallbackEndpoints
	cfg.RPC.RecordDir = ""
	cfg.RPC.Timeout = orDefault(cc.RPCTimeout, a.config.RPC.Timeout)
	cfg.Source = config.SourceConfig{NodeFeedSocket: cc.NodeFeedSocket, Feed: cc.Feed}
	if cc.Feed == nil {
		cfg.WindowStorage = window.Layout{}
	}
	cfg.Database = chainDatabase(a.config.Database, cc.ID)
	cfg.Indexer.StartHeight = cc.StartHeight
	cfg.Indexer.Workers = orDefault(cc.Workers, a.config.Indexer.Workers)
	if cc.StatePrefetch != nil {
		cfg.Indexer.StatePrefetch = *cc.StatePrefetch
	}
	if cc.StateBatchSize != nil {
		cfg.Indexer.StateBatchSize = *cc.StateBatchSize
	}
	if cc.AcquisitionQueue != nil {
		cfg.Indexer.AcquisitionQueue = *cc.AcquisitionQueue
	}
	if cc.QueueBlocks != nil {
		cfg.Indexer.QueueBlocks = *cc.QueueBlocks
	}
	if cc.QueueMaxBytes != nil {
		cfg.Indexer.QueueMaxBytes = *cc.QueueMaxBytes
	}
	cfg.Indexer.ChunkSize = orDefault(cc.BatchSize, a.config.Indexer.ChunkSize)
	cfg.Features = chainFeatures(a.config.Features, cc.Features)
	cfg.MultiChain = config.MultiChainConfig{}
	cfg.API.Enabled = false // the manager's App serves every chain's API, notifications included
	cfg.Verifier.Enabled = false
	return &cfg
}

// newChainIndexer builds one chain of multichain mode
// (multichain.IndexerFactory): an App of its own over the chain's database,
// so chains never share storage keys (D4).
func (a *App) newChainIndexer(ctx context.Context, cc *config.ChainConfig) (multichain.Indexer, error) {
	profile := cc.AdapterType
	if profile == "auto" {
		profile = "" // detected from the node
	}
	app, err := newApp(a.chainAppConfig(cc), a.logger.With(zap.String("chain", cc.ID)), StartOptions{GapRecovery: a.enableGapMode, Adapter: profile, CheckChain: a.checkChain})
	if err != nil {
		return nil, err
	}
	// Set before the manager runs the chain, which starts its sessions.
	app.rawObserver = a.rawObserver
	app.observation = a.observation // borrowed, never started/stopped by this child
	if err := app.attachPostgresStats(a.opsMonitor); err != nil {
		app.closeAfterFailedStart()
		return nil, fmt.Errorf("observation source: %w", err)
	}
	if cc.ChainID != 0 {
		id, err := app.client.GetChainID(ctx)
		if err == nil && (!id.IsUint64() || id.Uint64() != cc.ChainID) {
			err = fmt.Errorf("node at %s serves chain id %s, configured chain_id is %d", urlredact.URL(cc.RPCEndpoint), id, cc.ChainID)
		}
		if err != nil {
			app.closeAfterFailedStart()
			return nil, fmt.Errorf("chain id check: %w", err)
		}
	}
	return &chainIndexer{app: app}, nil
}

// chainIndexer runs one chain's App for the multichain manager.
type chainIndexer struct {
	app *App
}

// chainNotifications serves each running chain's notification service and
// stream connections to the API (api.ChainNotifications), besides its
// store (api.ChainStores).
type chainNotifications struct{ *multichain.Manager }

func (c chainNotifications) ChainNotifications(id string) (notifications.Service, *notifications.Streams, bool) {
	idx, ok := c.ChainIndexer(id)
	if !ok {
		return nil, nil, false
	}
	ci, ok := idx.(*chainIndexer)
	if !ok {
		return nil, nil, false
	}
	svc, ok := ci.app.notificationService.(*notifications.NotificationService)
	if !ok {
		return nil, nil, false
	}
	return svc, svc.Streams(), true
}

func (c *chainIndexer) Run(ctx context.Context) error { return c.app.Run(ctx) }
func (c *chainIndexer) Close()                        { c.app.Shutdown() }
func (c *chainIndexer) Store() port.QueryStore        { return c.app.storage }
func (c *chainIndexer) EventBus() *events.EventBus    { return c.app.eventBus }

func (c *chainIndexer) IndexedHeight(ctx context.Context) (uint64, error) {
	return c.app.storage.GetLatestHeight(ctx)
}

func (c *chainIndexer) NodeHeight(ctx context.Context) (uint64, error) {
	if c.app.managedFeed != nil {
		return c.app.profileSrc.Head(ctx)
	}
	n, _, err := c.app.fetcher.ObserveNodeHeight(ctx, 0)
	return n, err
}

func (c *chainIndexer) ObserveNodeHeight(ctx context.Context, maxAge time.Duration) (uint64, time.Duration, error) {
	if c.app.managedFeed != nil {
		start := time.Now()
		n, e := c.app.profileSrc.Head(ctx)
		return n, time.Since(start), e
	}
	return c.app.fetcher.ObserveNodeHeight(ctx, maxAge)
}
