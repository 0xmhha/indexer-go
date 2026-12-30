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
	"github.com/0xmhha/indexer-go/pkg/api"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/window"
	"go.uber.org/zap"
)

// chainAppFactory builds the App of one chain of multichain mode from its
// configuration, logger and chain profile ("" detects it from the node).
type chainAppFactory func(cfg *config.Config, log *zap.Logger, adapter string) (*App, error)

// multiChainSupervisor runs multichain mode: it creates the manager, gives
// each chain its configuration and builds the chain's App with the factory.
// The manager reports chain failures to the failure policy.
type multiChainSupervisor struct {
	config        *config.Config
	logger        *zap.Logger
	newChild      chainAppFactory
	failurePolicy multichain.FailurePolicy

	// manager is set by initManager and nil before or after it fails.
	manager *multichain.Manager
}

// newMultiChainSupervisor returns a supervisor of cfg's chains. It creates
// no manager; initManager does.
func newMultiChainSupervisor(cfg *config.Config, log *zap.Logger, newChild chainAppFactory, policy multichain.FailurePolicy) *multiChainSupervisor {
	return &multiChainSupervisor{config: cfg, logger: log, newChild: newChild, failurePolicy: policy}
}

// initMultiChain assembles the supervisor of multichain mode and creates its
// manager. The App keeps the supervisor only when the manager exists.
func (a *App) initMultiChain() error {
	s := a.newSupervisor()
	if err := s.initManager(); err != nil {
		return err
	}
	a.multichain = s
	return nil
}

// newSupervisor returns a supervisor whose chain Apps borrow this App's
// operations monitor and observation, and whose failures go to its
// failure policy.
func (a *App) newSupervisor() *multiChainSupervisor {
	return newMultiChainSupervisor(a.config, a.logger, a.newChainApp, a.chainFailure)
}

// newManagerConfig returns the manager's configuration: cfg's multichain
// settings and a copy of each chain entry, which takes the shared workers,
// batch size and RPC timeout where it leaves them zero. The manager fills the
// other defaults in place, so it gets copies and cfg's entries stay as
// written.
func newManagerConfig(cfg *config.Config) *multichain.ManagerConfig {
	chainConfigs := slices.Clone(cfg.MultiChain.Chains)
	for i := range chainConfigs {
		cc := &chainConfigs[i]
		cc.Workers = orDefault(cc.Workers, cfg.Indexer.Workers)
		cc.BatchSize = orDefault(cc.BatchSize, cfg.Indexer.ChunkSize)
		cc.RPCTimeout = orDefault(cc.RPCTimeout, cfg.RPC.Timeout)
	}

	return &multichain.ManagerConfig{
		Enabled:              true,
		Chains:               chainConfigs,
		HealthCheckInterval:  cfg.MultiChain.HealthCheckInterval,
		MaxUnhealthyDuration: cfg.MultiChain.MaxUnhealthyDuration,
		AutoRestart:          cfg.MultiChain.AutoRestart,
		AutoRestartDelay:     cfg.MultiChain.AutoRestartDelay,
	}
}

// initManager creates the manager of multichain mode. It starts every
// enabled chain with newChainIndexer.
func (s *multiChainSupervisor) initManager() error {
	managerConfig := newManagerConfig(s.config)

	manager, err := multichain.NewManager(managerConfig, s.newChainIndexer, s.logger)
	if err != nil {
		return fmt.Errorf("failed to create multi-chain manager: %w", err)
	}
	manager.SetFailurePolicy(s.failurePolicy)

	s.manager = manager
	s.logger.Info("Multi-chain manager created",
		zap.Int("chains", len(managerConfig.Chains)),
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
// the chain it was created under (/chains/{id}/). The result is a deep copy,
// so no chain shares a map, pointer or slice with another or with the shared
// settings.
func (s *multiChainSupervisor) chainAppConfig(cc *config.ChainConfig) *config.Config {
	cfg := *s.config
	// The root App owns capacity monitoring and the halt latch.
	cfg.Operations = opsguard.Config{}
	cfg.RPC.Endpoint = cc.RPCEndpoint
	if cc.CoalesceReads != nil {
		cfg.RPC.CoalesceReads = *cc.CoalesceReads
	}
	cfg.RPC.WSEndpoint = cc.WSEndpoint
	cfg.RPC.FallbackEndpoints = cc.FallbackEndpoints
	cfg.RPC.RecordDir = ""
	cfg.RPC.Timeout = orDefault(cc.RPCTimeout, s.config.RPC.Timeout)
	cfg.Source = config.SourceConfig{NodeFeedSocket: cc.NodeFeedSocket, Feed: cc.Feed}
	if cc.Feed == nil {
		cfg.WindowStorage = window.Layout{}
	}
	cfg.Database = chainDatabase(s.config.Database, cc.ID)
	cfg.Indexer.StartHeight = cc.StartHeight
	cfg.Indexer.Workers = orDefault(cc.Workers, s.config.Indexer.Workers)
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
	cfg.Indexer.ChunkSize = orDefault(cc.BatchSize, s.config.Indexer.ChunkSize)
	cfg.Features = chainFeatures(s.config.Features, cc.Features)
	cfg.MultiChain = config.MultiChainConfig{}
	cfg.API.Enabled = false // the manager's App serves every chain's API, notifications included
	// Chains run no verifier; nothing of its settings is shared with them.
	cfg.Verifier = config.VerifierConfig{}
	return cfg.Clone()
}

// newChainIndexer builds one chain of multichain mode
// (multichain.IndexerFactory): an App of its own over the chain's database,
// so chains never share storage keys (D4).
func (s *multiChainSupervisor) newChainIndexer(ctx context.Context, cc *config.ChainConfig) (multichain.Indexer, error) {
	profile := cc.AdapterType
	if profile == "auto" {
		profile = "" // detected from the node
	}
	app, err := s.newChild(s.chainAppConfig(cc), s.logger.With(zap.String("chain", cc.ID)), profile)
	if err != nil {
		return nil, err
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

// newChainApp is the root App's chainAppFactory: the chain's App shares the
// root's runtime flags, raw usage observer, observation and operations
// monitor.
func (a *App) newChainApp(cfg *config.Config, log *zap.Logger, adapter string) (*App, error) {
	app, err := newApp(cfg, log, StartOptions{GapRecovery: a.enableGapMode, Adapter: adapter, CheckChain: a.checkChain})
	if err != nil {
		return nil, err
	}
	// Set before the manager runs the chain, which starts its sessions.
	if err := app.ops.borrow(&a.ops, app.storage); err != nil {
		app.closeAfterFailedStart()
		return nil, fmt.Errorf("observation source: %w", err)
	}
	return app, nil
}

// chainIndexer runs one chain's App for the multichain manager.
type chainIndexer struct {
	app *App
}

// chainStores serves each running chain's store to the API (api.ChainStores)
// and describes it for /chains/{id}/version (api.ChainDescriptions).
type chainStores struct{ *multichain.Manager }

// app returns the App of a chain the manager runs.
func (c chainStores) app(id string) (*App, bool) {
	idx, ok := c.ChainIndexer(id)
	if !ok {
		return nil, false
	}
	ci, ok := idx.(*chainIndexer)
	if !ok {
		return nil, false
	}
	return ci.app, true
}

func (c chainStores) ChainDescription(id string) (api.ChainDescription, bool) {
	app, ok := c.app(id)
	if !ok {
		return api.ChainDescription{}, false
	}
	return app.chainDescription(), true
}

// ChainServices gives a chain's GraphQL API the services of that chain's App
// (api.ChainServices).
func (c chainStores) ChainServices(id string) (func(name string) feature.Service, bool) {
	app, ok := c.app(id)
	if !ok {
		return nil, false
	}
	return app.service, true
}

// chainNotifications serves, besides chainStores, each running chain's
// notification service and stream connections (api.ChainNotifications).
type chainNotifications struct{ chainStores }

func (c chainNotifications) ChainNotifications(id string) (notifications.Service, *notifications.Streams, bool) {
	app, ok := c.app(id)
	if !ok {
		return nil, nil, false
	}
	svc, ok := app.notificationService.(*notifications.NotificationService)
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

// multiChainRuntime is the run of multichain mode: it starts the manager,
// which starts every chain's App, and waits until the run's context ends.
type multiChainRuntime struct {
	manager *multichain.Manager
	logger  *zap.Logger
}

// newMultiChainRuntime returns the runtime that starts manager.
func newMultiChainRuntime(manager *multichain.Manager, logger *zap.Logger) *multiChainRuntime {
	return &multiChainRuntime{manager: manager, logger: logger}
}

// Run starts the manager and blocks until ctx ends, returning ctx's error,
// or returns the manager's start error.
func (r *multiChainRuntime) Run(ctx context.Context) error {
	r.logger.Info("Starting multi-chain manager")
	if err := r.manager.Start(ctx); err != nil {
		return fmt.Errorf("failed to start multi-chain manager: %w", err)
	}

	// Block until context is cancelled
	<-ctx.Done()
	return ctx.Err()
}

// Stop does nothing: Run returns when its context ends, and the App's
// release steps stop the manager (stepMultichain).
func (r *multiChainRuntime) Stop() {}
