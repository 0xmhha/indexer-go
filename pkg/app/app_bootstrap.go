package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"time"

	"github.com/0xmhha/indexer-go/internal/client"
	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/features/aa"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/source/era"
	"github.com/0xmhha/indexer-go/internal/source/nodefeed"
	"github.com/0xmhha/indexer-go/internal/token"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	"github.com/0xmhha/indexer-go/pkg/source"
	sourcerpc "github.com/0xmhha/indexer-go/pkg/source/rpc"
	"github.com/0xmhha/indexer-go/pkg/startup"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"
)

func newApp(cfg *config.Config, log *zap.Logger, opts StartOptions) (_ *App, err error) {
	if err := preflightExecution(cfg, opts); err != nil {
		return nil, err
	}
	if err := preflightFeeds(cfg, opts.GapRecovery); err != nil {
		return nil, err
	}
	app := &App{
		config:           cfg,
		logger:           log,
		enableGapMode:    opts.GapRecovery,
		forceAdapterType: opts.Adapter,
		checkChain:       opts.CheckChain,
		build:            opts.Build,
		bootstrapTrace:   opts.bootstrapTrace,
		shutdown:         shutdownCoordinator{trace: opts.releaseTrace},
	}
	// A failed start releases what it opened (the database lock above all),
	// so the caller can retry in the same process.
	defer func() {
		if err != nil {
			app.closeAfterFailedStart()
		}
	}()
	if err := app.runBootstrap(context.Background(), app.bootstrapSteps()); err != nil {
		return nil, err
	}
	return app, nil
}

// initClient initializes the Ethereum client and detects node type
func (a *App) initClient() error {
	clientCfg := &client.Config{
		Endpoint:      a.config.RPC.Endpoint,
		Timeout:       a.config.RPC.Timeout,
		Logger:        a.logger,
		Fallbacks:     a.config.RPC.FallbackEndpoints,
		RateLimit:     a.config.RPC.RateLimit,
		CoalesceReads: a.config.RPC.CoalesceReads,
	}
	if a.rpcEndpoint != nil {
		// The local record/replay endpoint already does the failover and
		// rate limiting (record) or needs none (replay).
		clientCfg.Fallbacks, clientCfg.RateLimit = nil, 0
		clientCfg.CoalesceReads = false
	}
	ethClient, err := client.NewClient(clientCfg)
	if err != nil {
		return fmt.Errorf("failed to create Ethereum client: %w", err)
	}

	a.client = ethClient
	a.logger.Info("Connected to Ethereum node", zap.String("endpoint", urlredact.URL(a.config.RPC.Endpoint)))

	// The chain profile: the one --adapter names, otherwise detected.
	ctx := context.Background()
	a.profileSrc, a.profileErr = sourcerpc.Select(ctx, a.client.RPCClient(), a.forceAdapterType)
	if a.profileErr == nil {
		a.profile = a.profileSrc.Profile()
		a.profileSrc.SetLogger(a.logger)
		a.logger.Info("Chain profile selected", zap.String("profile", a.profile.ID()))
		if a.checkChain != nil {
			infoCtx, cancel := context.WithTimeout(ctx, a.config.RPC.Timeout)
			info, err := sourcerpc.NodeInfo(infoCtx, a.client.RPCClient())
			cancel()
			if err != nil {
				return fmt.Errorf("check the node's chain: %w", err)
			}
			if err := a.checkChain(info, a.profile); err != nil {
				return err
			}
		}
	}

	return nil
}

// featureChainID is the node's chain id as feature.Deps takes it: 0 if it is
// unknown or does not fit.
func (a *App) featureChainID() uint64 {
	if a.chainID == nil || !a.chainID.IsUint64() {
		return 0
	}
	return a.chainID.Uint64()
}

// testConnection tests the Ethereum client connection
func (a *App) testConnection(ctx context.Context) error {
	chainID, err := a.client.GetChainID(ctx)
	if err != nil {
		return fmt.Errorf("failed to get chain ID: %w", err)
	}

	a.logger.Info("Connected to chain", zap.String("chain_id", chainID.String()))
	a.chainID = chainID
	if svc, ok := a.notificationService.(interface{ SetChainID(uint64) }); ok && chainID.IsUint64() {
		svc.SetChainID(chainID.Uint64())
	}
	return nil
}

// initStorageOnly opens the store without what needs a node connection
// (completeStorageInit). Multichain mode uses it alone: each chain has its own.
func (a *App) initStorageOnly(ctx context.Context) error {
	apiProcess := a.config.NodeRole() == config.RoleAPI
	var writable []string
	if apiProcess && a.config.Notifications.Enabled {
		writable = notifications.KeyPrefixes() // the API process manages notification settings
	}
	var with []func(*postgres.Options)
	tables, err := declaredTables(a.config, a.featureOverrides())
	if err != nil {
		return err
	}
	if tables != nil {
		with = append(with, tables)
	}
	baseStore, err := openStore(ctx, &a.config.Database, apiProcess, writable, a.logger, with...)
	if err != nil {
		return fmt.Errorf("failed to create storage: %w", err)
	}
	if r, ok := baseStore.(interface{ SetOrphanRetention(uint64) }); ok {
		r.SetOrphanRetention(a.config.Indexer.OrphanRetention)
	}

	a.storage = baseStore
	if err := a.configureExecutionIngressOwner(ctx); err != nil {
		return fmt.Errorf("execution ingress ownership: %w", err)
	}
	if err := a.ops.attachStats(a.storage, a.ops.monitor); err != nil {
		return fmt.Errorf("observation source: %w", err)
	}

	a.logger.Info("Base storage initialized",
		storeLocation(&a.config.Database),
	)

	return nil
}

// completeStorageInit completes storage initialization for single-chain mode
// It gives the store the node for genesis balances and runs additional setup
func (a *App) completeStorageInit(ctx context.Context) error {
	if a.config.Source.Execution != nil {
		return a.checkExecutionStorage(ctx)
	}
	// Accounts without a recorded balance are answered from the node.
	if g, ok := a.storage.(storage.GenesisBalanceConfigurer); ok {
		g.SetGenesisBalanceResolver(a.client)
		a.logger.Info("Genesis balance lookup enabled")
	}

	// Preparation steps of the linked-in chain packages (pkg/startup).
	startup.Run(ctx, startup.Env{Config: a.config, Storage: a.storage, Logger: a.logger}, func(name string, err error) {
		a.logger.Warn("Startup step failed", zap.String("step", name), zap.Error(err))
	})

	// Log latest indexed height
	latestHeight, err := a.storage.GetLatestHeight(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			a.logger.Info("No blocks indexed yet, starting from configured height",
				zap.Uint64("start_height", a.config.Indexer.StartHeight),
			)
		} else {
			a.logger.Warn("Failed to get latest indexed block", zap.Error(err))
		}
	} else {
		a.logger.Info("Resuming from latest indexed block", zap.Uint64("latest_height", latestHeight))
	}

	return nil
}

// initStorage initializes the storage layer (legacy method for compatibility)
//
//nolint:unused
func (a *App) initStorage(ctx context.Context) error {
	if err := a.initStorageOnly(ctx); err != nil {
		return err
	}
	return a.completeStorageInit(ctx)
}

// initEventBus initializes the event bus
func (a *App) initEventBus() {
	// A zero size (configuration built without defaults) would make the
	// publish channel unbuffered and drop every event.
	if a.config.EventBus.PublishBufferSize <= 0 {
		a.config.EventBus.PublishBufferSize = constants.DefaultEventBusPublishBuffer
	}
	if a.config.EventBus.SubscriberBufferSize <= 0 {
		a.config.EventBus.SubscriberBufferSize = constants.DefaultEventBusSubscriberBuffer
	}
	a.eventBus = events.NewEventBus(a.config.EventBus.PublishBufferSize, a.config.EventBus.SubscriberBufferSize)
	go a.eventBus.Run()

	a.logger.Info("EventBus initialized",
		zap.Int("publish_buffer", a.config.EventBus.PublishBufferSize),
		zap.Int("subscriber_buffer", a.config.EventBus.SubscriberBufferSize),
	)
}

// configureNotificationsForChain tells the notification service the chain
// profile's native coin contract, whose Transfer logs are not token
// transfers.
func (a *App) configureNotificationsForChain() {
	svc, ok := a.notificationService.(interface {
		SetNonTokenTransferContracts(...common.Address)
	})
	if !ok || a.profile == nil {
		return
	}
	if addr := coinContract(a.profile); addr != nil {
		svc.SetNonTokenTransferContracts(*addr)
	}
}

// coinContract is profile's contract for the chain's own coin, nil when it
// has none or profile is nil.
func coinContract(profile chains.Profile) *common.Address {
	if addr, ok := chains.NativeCoinContract(profile); ok {
		return &addr
	}
	return nil
}

// configureKnownTokens gives the store the chain profile's native coin
// contract and the token metadata the profile defines on the node's chain
// (chains.KnownTokenProfile), which GetTokenBalances uses before stored or
// fetched metadata. It runs after the profile is selected and the chain id
// read, before the API serves reads. A process that could not select a
// profile stops here: without the contract its store would add up native
// moves as a token balance.
func (a *App) configureKnownTokens() error {
	if a.profileErr != nil {
		return fmt.Errorf("detect chain profile: %w", a.profileErr)
	}
	if a.profile == nil {
		return nil
	}
	if err := injectNativeCoin(a.storage, a.profile); err != nil {
		return err
	}
	if a.chainID == nil {
		return nil
	}
	return injectKnownTokens(a.storage, a.profile, a.chainID)
}

// injectKnownTokens gives store the token metadata profile defines on the
// chain chainID. A profile that defines none changes nothing. When it
// defines some, a chain id over 64 bits or a store that cannot take them
// is an error: the definitions would otherwise be lost without notice. So
// is a native view with decimals the native balance cannot be shown at.
func injectKnownTokens(store storage.Storage, profile chains.Profile, chainID *big.Int) error {
	if !chainID.IsUint64() {
		if !chains.DefinesKnownTokens(profile) {
			return nil
		}
		return fmt.Errorf("chain profile %s defines token metadata per 64-bit chain id; the node's chain id %s does not fit", profile.ID(), chainID)
	}
	known := chains.KnownTokensOf(profile, chainID.Uint64())
	if len(known) == 0 {
		return nil
	}
	for _, contract := range slices.SortedFunc(maps.Keys(known), common.Address.Cmp) {
		if t := known[contract]; t.NativeView && (t.Decimals < 0 || t.Decimals > chains.NativeDecimals) {
			return fmt.Errorf("chain profile %s: token %s shows the native balance with %d decimals, not 0 to %d",
				profile.ID(), contract.Hex(), t.Decimals, chains.NativeDecimals)
		}
	}
	s, ok := store.(storage.KnownTokensConfigurer)
	if !ok {
		return fmt.Errorf("chain profile %s defines token metadata the %T store cannot take", profile.ID(), store)
	}
	s.SetKnownTokens(known)
	return nil
}

// injectNativeCoin gives store profile's native coin contract. A store that
// cannot take it would add up the contract's Transfer logs as a token
// balance, so that is an error.
func injectNativeCoin(store storage.Storage, profile chains.Profile) error {
	contract, ok := chains.NativeCoinContract(profile)
	if !ok {
		return nil
	}
	s, ok := store.(storage.KnownTokensConfigurer)
	if !ok {
		return fmt.Errorf("chain profile %s has a native coin contract the %T store cannot take", profile.ID(), store)
	}
	s.SetNativeCoinContract(contract)
	return nil
}

// initNotificationService initializes the notification service if enabled
func (a *App) initNotificationService() error {
	if !a.config.Notifications.Enabled {
		a.logger.Debug("Notification service disabled")
		return nil
	}

	for _, label := range a.config.Notifications.OperatorLabels {
		if _, ok := a.config.API.Keys[label]; !ok {
			a.logger.Warn("notifications.operator_labels names a label without a key in api.keys", zap.String("label", label))
		}
	}
	if a.config.Notifications.AllowPrivateDestinations {
		a.logger.Warn("notifications.allow_private_destinations: webhooks may reach internal addresses (development only)")
	}

	// Convert config to notification service config
	notifConfig := &notifications.Config{
		Enabled:             a.config.Notifications.Enabled,
		OperatorLabels:      a.config.Notifications.OperatorLabels,
		MaxSettingsPerOwner: a.config.Notifications.MaxSettingsPerOwner,
		MaxStreamsPerOwner:  a.config.Notifications.MaxStreamsPerOwner,

		DestinationRateLimit: a.config.Notifications.DestinationRateLimit,
		DestinationBurst:     a.config.Notifications.DestinationBurst,
		Webhook: notifications.WebhookConfig{
			Enabled:         a.config.Notifications.Webhook.Enabled,
			Timeout:         a.config.Notifications.Webhook.Timeout,
			MaxRetries:      a.config.Notifications.Webhook.MaxRetries,
			MaxConcurrent:   a.config.Notifications.Webhook.MaxConcurrent,
			AllowedHosts:    a.config.Notifications.Webhook.AllowedHosts,
			SignatureHeader: a.config.Notifications.Webhook.SignatureHeader,

			VerifyDestinations: a.config.Notifications.Webhook.VerifyDestinations,

			AllowPrivateDestinations: a.config.Notifications.AllowPrivateDestinations,
		},
		Email: notifications.EmailConfig{
			Enabled:            a.config.Notifications.Email.Enabled,
			SMTPHost:           a.config.Notifications.Email.SMTPHost,
			SMTPPort:           a.config.Notifications.Email.SMTPPort,
			SMTPUsername:       a.config.Notifications.Email.SMTPUsername,
			SMTPPassword:       a.config.Notifications.Email.SMTPPassword,
			FromAddress:        a.config.Notifications.Email.FromAddress,
			FromName:           a.config.Notifications.Email.FromName,
			UseTLS:             a.config.Notifications.Email.UseTLS,
			MaxRecipients:      a.config.Notifications.Email.MaxRecipients,
			RateLimitPerMinute: a.config.Notifications.Email.RateLimitPerMinute,
		},
		Slack: notifications.SlackConfig{
			Enabled:            a.config.Notifications.Slack.Enabled,
			Timeout:            a.config.Notifications.Slack.Timeout,
			MaxRetries:         a.config.Notifications.Slack.MaxRetries,
			DefaultUsername:    a.config.Notifications.Slack.DefaultUsername,
			DefaultIconEmoji:   a.config.Notifications.Slack.DefaultIconEmoji,
			RateLimitPerMinute: a.config.Notifications.Slack.RateLimitPerMinute,

			AllowPrivateDestinations: a.config.Notifications.AllowPrivateDestinations,
		},
		Retry: notifications.RetryConfig{
			MaxAttempts:  a.config.Notifications.Retry.MaxAttempts,
			InitialDelay: a.config.Notifications.Retry.InitialDelay,
			MaxDelay:     a.config.Notifications.Retry.MaxDelay,
			Multiplier:   a.config.Notifications.Retry.Multiplier,
		},
		Queue: notifications.QueueConfig{
			BufferSize:    a.config.Notifications.Queue.BufferSize,
			Workers:       a.config.Notifications.Queue.Workers,
			BatchSize:     a.config.Notifications.Queue.BatchSize,
			FlushInterval: a.config.Notifications.Queue.FlushInterval,
		},
		Storage: notifications.StorageConfig{
			HistoryRetention:        a.config.Notifications.Storage.HistoryRetention,
			MaxSettingsPerUser:      a.config.Notifications.Storage.MaxSettingsPerUser,
			MaxPendingNotifications: a.config.Notifications.Storage.MaxPendingNotifications,
		},
	}

	// The notification service stores its data in the indexer database
	kvStore, ok := a.storage.(notifications.KeyValueStore)
	if !ok {
		return fmt.Errorf("storage does not support key-value access for notifications")
	}

	// Create notification storage
	notifStorage := notifications.NewPebbleStorage(kvStore)

	// Create notification service
	service := notifications.NewService(notifConfig, notifStorage, a.eventBus, a.logger)

	// Version 2 payloads read transactions, receipts and blocks. Multichain
	// chains are Apps of their own and each gets its own store here.
	service.SetBodyReader(a.storage)

	// Register handlers
	if notifConfig.Webhook.Enabled {
		service.RegisterHandler(notifications.NewWebhookHandler(&notifConfig.Webhook, a.logger))
	}
	if notifConfig.Email.Enabled {
		service.RegisterHandler(notifications.NewEmailHandler(&notifConfig.Email, a.logger))
	}
	if notifConfig.Slack.Enabled {
		service.RegisterHandler(notifications.NewSlackHandler(&notifConfig.Slack, a.logger))
	}

	a.notificationService = service

	a.logger.Info("Notification service initialized",
		zap.Bool("webhook_enabled", notifConfig.Webhook.Enabled),
		zap.Bool("email_enabled", notifConfig.Email.Enabled),
		zap.Bool("slack_enabled", notifConfig.Slack.Enabled),
		zap.Int("worker_count", notifConfig.Queue.Workers),
	)

	return nil
}

// streamNotifications makes the notification service consume the change
// stream as its own consumer group, so no event of an indexed block is
// lost before its notifications are stored. Without the outbox the service
// keeps its event bus subscription.
func (a *App) streamNotifications() error {
	svc, ok := a.notificationService.(*notifications.NotificationService)
	if !ok || a.fetcher == nil {
		return nil
	}
	// Fast settings are evaluated as blocks are fetched, before the commit.
	a.fetcher.SetBlockTap(svc)
	if a.fetcher.Stream() == nil {
		return nil
	}
	if err := svc.SetStream(a.fetcher.Stream(), notifications.DefaultStreamGroup); err != nil {
		return fmt.Errorf("notifications: %w", err)
	}
	return nil
}

// initFetcher initializes the block fetcher
func (a *App) initFetcher(ctx context.Context) error {
	if a.config.Source.Feed != nil {
		return a.initManagedFeed(ctx)
	}
	// Real-time mode: Use shorter RetryDelay for batch_size=1
	retryDelay := time.Second * 5
	if a.config.Indexer.ChunkSize == 1 {
		retryDelay = time.Millisecond * 200
	}

	fetcherConfig := &fetch.Config{
		StatePrefetch:    a.config.Indexer.StatePrefetch,
		PipelineMetrics:  a.config.Indexer.PipelineMetrics,
		StateMaxBytes:    a.config.Indexer.StateMaxBytes,
		AcquisitionQueue: a.config.Indexer.AcquisitionQueue,
		QueueBlocks:      a.config.Indexer.QueueBlocks,
		QueueMaxBytes:    a.config.Indexer.QueueMaxBytes,
		StartHeight:      a.config.Indexer.StartHeight,
		BatchSize:        a.config.Indexer.ChunkSize,
		MaxRetries:       3,
		RetryDelay:       retryDelay,
		NumWorkers:       a.config.Indexer.Workers,
		RPCTimeout:       a.config.RPC.Timeout,
		PollInterval:     a.config.Indexer.PollInterval,
		Finality:         a.config.Indexer.Finality,
		Confirmations:    a.config.Indexer.Confirmations,
		NoOutbox:         !a.config.EventBus.Outbox,
		OutboxRetain:     a.config.EventBus.OutboxRetention,
		StreamGroup:      a.config.Node.ID,
	}

	a.fetcher = fetch.NewFetcher(a.client, a.storage, fetcherConfig, a.logger, a.eventBus)
	a.logger.Info("Fetcher initialized",
		zap.Duration("retry_delay", retryDelay),
		zap.Int("batch_size", a.config.Indexer.ChunkSize),
	)

	// The chain profile decodes blocks and gives the default features.
	if a.profileErr != nil {
		return fmt.Errorf("detect chain profile: %w", a.profileErr)
	}
	profile, src := a.profile, a.profileSrc
	var blocks source.Source = src
	if dir := a.config.Source.EraDir; dir != "" {
		es, err := era.OpenDir(dir, profile)
		if err != nil {
			return fmt.Errorf("open era1 archives: %w", err)
		}
		a.eraSource = es
		chained := &source.Chained{First: es, Then: src}
		if err := chained.CheckJoin(ctx); err != nil {
			return fmt.Errorf("era1 archives in %s: %w", dir, err)
		}
		blocks = chained
		first, last := es.Range()
		a.logger.Info("Reading history from era1 archives", zap.String("dir", dir), zap.Uint64("first", first), zap.Uint64("last", last))
	}
	blocks, err := a.declaredSource(src, blocks)
	if err != nil {
		return err
	}
	if socket := a.config.Source.NodeFeedSocket; socket != "" {
		if a.config.Source.EraDir != "" || a.config.DeclaredMode() || !a.config.Indexer.AcquisitionQueue || !a.config.Indexer.StatePrefetch {
			return fmt.Errorf("node-feed requires full queued state preparation without era archives")
		}
		id, err := a.client.GetChainID(ctx)
		if err != nil {
			return err
		}
		if !id.IsUint64() {
			return fmt.Errorf("node-feed chain id exceeds uint64")
		}
		feed, err := nodefeed.New(ctx, nodefeed.Config{Socket: socket, ChainID: id.Uint64(), Timeout: a.config.RPC.Timeout, Consumer: a.config.Node.ID + "|" + a.config.Database.Path + "|" + a.config.Database.Postgres.Schema}, src)
		if err != nil {
			return err
		}
		a.nodeFeed, blocks = feed, feed
		if resolver, ok := a.storage.(storage.GenesisBalanceConfigurer); ok {
			resolver.SetGenesisBalanceResolver(feed)
		}
	}
	a.fetcher.SetSource(blocks)
	a.fetcher.SetStateSource(src)
	a.logger.Info("Reading blocks through chain profile", zap.String("profile", profile.ID()))

	enabled, err := feature.Enabled(a.defaultFeatures(profile), a.featureOverrides())
	if err != nil {
		return err
	}
	if err := a.checkDeclaredFeatures(enabled); err != nil {
		return err
	}
	deps := feature.Deps{
		PrepareConcurrency: orDefault(a.config.Indexer.StateWorkers, 4),
		StateBatchSize:     orDefault(a.config.Indexer.StateBatchSize, 1),
		Storage:            a.storage,
		Logger:             a.logger,
		Profile:            profile,
		Publish:            a.fetcher.Publish,
		BalanceAt:          a.fetcher.BalanceAt,
		BalanceAtHash:      a.fetcher.BalanceAtHash,
		BalanceBatchAtHash: a.fetcher.BalanceBatchAtHash,
		BlockAt:            a.fetcher.BlockAt,
		Contracts:          token.NewEthClientAdapter(a.client.EthClient()),
		Settings:           a.config.FeatureSettings,
		ChainID:            a.featureChainID(),
	}
	if a.nodeFeed != nil {
		deps.BalanceAt = a.nodeFeed.BalanceAt
		deps.BalanceAtHash = a.nodeFeed.BalanceAtHash
		deps.BalanceBatchAtHash = a.nodeFeed.BalanceBatchAtHash
	}
	if a.config.Source.Execution != nil {
		deps.NativeBalances = feature.NativeBalancesFromContext
		deps.BalanceAt, deps.BalanceAtHash, deps.BalanceBatchAtHash = nil, nil, nil
		deps.BlockAt = a.storage.GetBlock
	}
	pipeline, err := feature.Build(enabled, deps)
	if err != nil {
		return err
	}
	a.fetcher.SetFeatures(pipeline)
	a.features = pipeline
	a.logger.Info("Features enabled", zap.Strings("features", pipeline.Features()))
	if a.config.Source.Execution != nil {
		return a.initExecution(ctx)
	}

	// Old blocks are processed for newly enabled features before ingest
	// starts; events are not published for them.
	backfillDeps := deps
	backfillDeps.Publish = func(events.Event) bool { return true }
	backfill, err := feature.Build(enabled, backfillDeps)
	if err != nil {
		return err
	}
	if backfillCommitHook != nil {
		a.fetcher.SetBeforeCommitHook(backfillCommitHook)
		defer a.fetcher.SetBeforeCommitHook(nil)
	}
	if resetCommitHook != nil {
		a.fetcher.SetBeforeStateCommitHook(resetCommitHook)
		defer a.fetcher.SetBeforeStateCommitHook(nil)
	}
	if err := a.fetcher.CheckFinality(ctx); err != nil {
		return err
	}
	if err := a.checkNodeState(ctx, pipeline.Units(), pipeline.Features()); err != nil {
		return err
	}
	return a.fetcher.Recover(ctx, pipeline.Units(), backfill)
}

// featureOverrides returns the configured feature overrides. The older
// account_abstraction.enabled: false still turns off the ERC-4337 and
// ERC-7579 features unless the features section names them.
func (a *App) featureOverrides() map[string]bool {
	overrides := a.config.FeatureOverrides()
	if !a.config.AccountAbstraction.Enabled {
		for _, name := range []string{aa.ERC4337, aa.ERC7579} {
			if _, set := overrides[name]; !set {
				overrides[name] = false
			}
		}
	}
	return overrides
}

// validateConfig checks what only the engine knows about a configuration
// that passed Config.Validate: the databases its chains map to and the
// read-only setting it refuses.
func validateConfig(cfg *config.Config) error {
	if _, err := databases(cfg); err != nil {
		return err
	}
	if err := validateDeclaredTables(cfg); err != nil {
		return err
	}
	if cfg.Database.ReadOnly {
		return fmt.Errorf("database.readonly is not supported: an API process opens the database read-only with node.role: %s", config.RoleAPI)
	}
	return nil
}
