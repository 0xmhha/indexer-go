package app

import (
	"fmt"
	"time"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/api"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"go.uber.org/zap"
)

// initAPIServer initializes the API server
func (a *App) initAPIServer() error {
	a.logger.Info("Initializing API server...")

	// The RPC proxy and the contract verifier serve the API only, so an
	// ingest process, which serves health and metrics, builds neither.
	ingest := a.config.NodeRole() == config.RoleIngest

	// Initialize RPC Proxy for contract call queries (single-chain mode;
	// multichain mode has no process-wide node)
	if a.client != nil && !ingest {
		if err := a.initRPCProxy(); err != nil {
			a.logger.Warn("Failed to initialize RPC Proxy, contract call queries will be disabled", zap.Error(err))
		}
	}

	// Initialize Contract Verifier for Etherscan-compatible API; it stores
	// what it verifies, so an API process (read-only) has none.
	if a.config.NodeRole() != config.RoleAPI && !ingest {
		if err := a.initContractVerifier(); err != nil {
			a.logger.Warn("Failed to initialize Contract Verifier, contract verification will be disabled", zap.Error(err))
		}
	}

	apiConfig := &api.Config{
		// The measured cohosted pool4 policy keeps one short-read slot.
		// Other budgets and dedicated API/ingest roles retain their capacity.
		ReserveQueryReader:   a.config.NodeRole() == config.RoleAll && a.config.Database.Postgres.MaxConns == 4,
		Host:                 a.config.API.Host,
		Port:                 a.config.API.Port,
		ReadTimeout:          constants.DefaultReadTimeout,
		WriteTimeout:         constants.DefaultWriteTimeout,
		IdleTimeout:          constants.DefaultIdleTimeout,
		EnableCORS:           a.config.API.EnableCORS,
		AllowedOrigins:       a.config.API.AllowedOrigins,
		TrustedProxies:       a.config.API.TrustedProxies,
		EnableRateLimit:      a.config.API.RateLimit.Enabled,
		RateLimitPerSecond:   a.config.API.RateLimit.PerSecond,
		RateLimitBurst:       a.config.API.RateLimit.Burst,
		DeclaredOnly:         a.config.DeclaredMode(),
		GraphQLMaxDepth:      a.config.API.GraphQL.MaxDepth,
		GraphQLMaxComplexity: a.config.API.GraphQL.MaxComplexity,
		MaxOffset:            a.config.API.MaxOffset,

		GraphQLMaxExecutionTime:              a.config.API.GraphQL.MaxExecutionTime,
		JSONRPCMaxExecutionTime:              a.config.API.JSONRPC.MaxExecutionTime,
		MaxConcurrentStatistics:              a.config.API.MaxConcurrentStatistics,
		GraphQLMaxSubscriptionConnections:    a.config.API.GraphQL.MaxSubscriptionConnections,
		GraphQLMaxSubscriptionsPerConnection: a.config.API.GraphQL.MaxSubscriptionsPerConnection,
		SubscriptionMaxCatchUpReads:          a.config.API.SubscriptionMaxCatchUpReads,
		MaxSubscriptionConnectionsPerClient:  a.config.API.MaxSubscriptionConnectionsPerClient,
		SubscriptionInitTimeout:              a.config.API.SubscriptionInitTimeout,

		JSONRPCMaxFiltersPerClient: a.config.API.JSONRPC.MaxFiltersPerClient,
		MaxHeaderBytes:             constants.DefaultMaxHeaderBytes,
		EnableGraphQL:              a.config.API.EnableGraphQL,
		EnableJSONRPC:              a.config.API.EnableJSONRPC,
		EnableREST:                 a.config.API.EnableREST,
		GraphQLPath:                constants.DefaultGraphQLPath,
		GraphQLPlaygroundPath:      constants.DefaultGraphQLPlaygroundPath,
		JSONRPCPath:                constants.DefaultJSONRPCPath,
		ShutdownTimeout:            constants.DefaultShutdownTimeout,
	}
	apiConfig.EnableWebSocketKeepAlive = a.config.API.EnableWebSocketKeepAlive
	if ingest {
		// API processes serve the API (R4-1); this one serves health and
		// metrics.
		apiConfig.HealthOnly = true
		apiConfig.EnableGraphQL, apiConfig.EnableJSONRPC = false, false
		apiConfig.EnableREST = false
	}
	apiConfig.EnableAPIKeyAuth = a.config.API.EnableKeyAuth
	apiConfig.KeyScopes = a.config.API.KeyScopes
	if len(a.config.API.Keys) > 0 {
		apiConfig.APIKeys = make(map[string]string, len(a.config.API.Keys))
		for label, key := range a.config.API.Keys {
			apiConfig.APIKeys[key] = label
		}
	} else if a.config.Notifications.Enabled {
		a.logger.Warn("No api.keys: the notification API refuses every request")
	}
	apiConfig.DirectSubscriptions = !a.config.API.SubscriptionEngine
	apiConfig.StreamResume = a.config.EventBus.Outbox

	// Create API server with optional RPC Proxy, Notification Service, and Verifier
	serverOpts := &api.ServerOptions{
		RPCProxy:            a.rpcProxy,
		NotificationService: a.notificationService,
		Build:               apiBuildInfo(a.build),
	}
	// Multichain mode has no chain of its own: its chains are described
	// under /chains/{id}/.
	if a.multichain == nil {
		serverOpts.Chain = a.chainDescription()
		serverOpts.Services = a.service
	}
	setVerification(serverOpts, a.contractVerifier, a.config.Verifier)
	var store port.QueryStore // nil in multichain mode: chains are served under /chains/{id}/
	if a.storage != nil {
		store = a.storage
	}
	if a.multichain != nil {
		stores := chainStores{a.multichain.manager}
		serverOpts.Chains = stores
		if a.config.Notifications.Enabled {
			serverOpts.Chains = chainNotifications{stores}
		}
	}
	if a.config.MCP.Enabled {
		server, err := a.httpMCPServer()
		if err != nil {
			return fmt.Errorf("failed to create MCP server: %w", err)
		}
		serverOpts.MCP = server
	}
	// The stream is served by the process that evaluates blocks: not by an
	// API process, whose ingest process creates the notifications.
	if svc, ok := a.notificationService.(*notifications.NotificationService); ok && a.config.NodeRole() != config.RoleAPI {
		serverOpts.NotificationStreams = svc.Streams()
	}
	apiServer, err := api.NewServerWithOptions(apiConfig, a.logger, store, serverOpts)
	if err != nil {
		return fmt.Errorf("failed to create API server: %w", err)
	}

	apiServer.SetEventBus(a.eventBus)
	a.apiServer = apiServer

	// Start API server in goroutine
	go func() {
		if err := a.apiServer.Start(); err != nil {
			a.logger.Error("API server failed", zap.Error(err))
		}
	}()

	a.logger.Info("API server started",
		zap.String("address", apiConfig.Address()),
		zap.Bool("graphql", apiConfig.EnableGraphQL),
		zap.Bool("jsonrpc", apiConfig.EnableJSONRPC),
		zap.Bool("rpc_proxy", a.rpcProxy != nil),
		zap.Bool("notifications", a.notificationService != nil),
		zap.Bool("verifier", a.contractVerifier != nil),
	)

	return nil
}

// initRPCProxy initializes the RPC Proxy for contract call queries
func (a *App) initRPCProxy() error {
	// Create RPC Proxy configuration
	proxyConfig := rpcproxy.DefaultConfig()

	// Get underlying eth and rpc clients from the indexer client
	ethClient := a.client.EthClient()
	rpcClient := a.client.RPCClient()

	// Create RPC Proxy
	proxy := rpcproxy.NewProxy(ethClient, rpcClient, a.storage, proxyConfig, a.logger)

	// Start the proxy
	if err := proxy.Start(); err != nil {
		return fmt.Errorf("failed to start RPC proxy: %w", err)
	}

	a.rpcProxy = proxy
	// GetTokenBalances reads the metadata of tokens not indexed yet from
	// the node through the proxy (its cache, rate limit, circuit breaker).
	a.storage.SetTokenMetadataFetcher(&proxyTokenMetadata{proxy: proxy, logger: a.logger})
	a.logger.Info("RPC Proxy initialized",
		zap.String("endpoint", urlredact.URL(a.config.RPC.Endpoint)),
	)

	return nil
}

// msgUnrestrictedDownload warns that any released solc can be requested.
const msgUnrestrictedDownload = "solc auto download has no version limit; set verifier.allowed_versions"

// newCompilerConfig maps the verifier settings to the compiler's.
func newCompilerConfig(v config.VerifierConfig) *compiler.Config {
	return &compiler.Config{
		BinDir:             v.SolcBinDir,
		CacheDir:           v.SolcCacheDir,
		MaxCompilationTime: v.MaxCompilationTime,
		CacheEnabled:       true,
		AutoDownload:       v.AutoDownload,
		AllowedVersions:    v.AllowedVersions,
	}
}

// setVerification gives the server the verifier and the time the
// verifyContract mutation waits for it.
func setVerification(opts *api.ServerOptions, v verifier.Verifier, cfg config.VerifierConfig) {
	opts.Verifier = v
	opts.VerificationTimeout = verification.SyncTimeout(time.Duration(cfg.MaxCompilationTime) * time.Second)
}

// initContractVerifier initializes the contract verification service
func (a *App) initContractVerifier() error {
	if !a.config.Verifier.Enabled {
		a.logger.Debug("Contract verifier disabled")
		return nil
	}

	if a.client == nil {
		a.logger.Warn("Cannot initialize contract verifier: no client available")
		return nil
	}

	// Create Solidity compiler
	solcCompiler, err := compiler.NewSolcCompiler(newCompilerConfig(a.config.Verifier))
	if err != nil {
		return fmt.Errorf("failed to create Solidity compiler: %w", err)
	}

	// Create verifier configuration
	verifierCfg := verifier.DefaultConfig(solcCompiler, a.client.EthClient())
	verifierCfg.AllowMetadataVariance = a.config.Verifier.AllowMetadataVariance

	// Create contract verifier
	contractVerifier, err := verifier.NewContractVerifier(verifierCfg)
	if err != nil {
		if cerr := solcCompiler.Close(); cerr != nil {
			a.logger.Warn("Failed to close Solidity compiler", zap.Error(cerr))
		}
		return fmt.Errorf("failed to create contract verifier: %w", err)
	}

	a.contractVerifier = contractVerifier

	if a.config.Verifier.AutoDownload && len(a.config.Verifier.AllowedVersions) == 0 {
		a.logger.Warn(msgUnrestrictedDownload)
	}

	a.logger.Info("Contract verifier initialized",
		zap.String("solc_bin_dir", a.config.Verifier.SolcBinDir),
		zap.Bool("auto_download", a.config.Verifier.AutoDownload),
		zap.Int("allowed_versions", len(a.config.Verifier.AllowedVersions)),
		zap.Bool("allow_metadata_variance", a.config.Verifier.AllowMetadataVariance),
	)

	return nil
}
