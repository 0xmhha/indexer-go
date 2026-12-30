package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/0xmhha/indexer-go/internal/urlredact"
)

// isFalse reports whether an optional setting was set to false.
func isFalse(b *bool) bool { return b != nil && !*b }

// Validate validates the configuration
func (c *Config) Validate() error {
	if err := c.validateExecution(); err != nil {
		return err
	}
	if err := c.validateOperations(); err != nil {
		return err
	}
	if err := c.validateNodeFeed(); err != nil {
		return err
	}
	if err := c.validateRPCEndpoint(); err != nil {
		return err
	}
	if err := c.validateMultiChain(); err != nil {
		return err
	}
	if err := c.validateRPC(); err != nil {
		return err
	}
	if err := c.validateIngestPolicy(); err != nil {
		return err
	}
	if err := c.validateDatabase(); err != nil {
		return err
	}
	if err := c.API.validate(); err != nil {
		return err
	}
	if err := c.validateAPISelection(); err != nil {
		return err
	}
	if err := c.validateNotifications(); err != nil {
		return err
	}
	if err := c.validateLog(); err != nil {
		return err
	}
	if err := c.validateIndexer(); err != nil {
		return err
	}
	if err := c.validateEventBus(); err != nil {
		return err
	}
	if err := c.validateNode(); err != nil {
		return err
	}
	return c.validateMCP()
}

// validateOperations checks window storage, the operations guard and its observation.
func (c *Config) validateOperations() error {
	if err := c.WindowStorage.Validate(); err != nil {
		return fmt.Errorf("window_storage: %w", err)
	}
	if err := c.Operations.WithDefaults().Validate(); err != nil {
		return err
	}
	if c.Operations.Observation != nil && c.Operations.Observation.Enabled && (c.Database.Driver != DriverPostgres || c.Database.Postgres.MaxConns != 4) {
		return fmt.Errorf("operations.observation requires PostgreSQL max_conns=4")
	}
	return nil
}

// validateNodeFeed checks the node feed socket.
func (c *Config) validateNodeFeed() error {
	if !c.MultiChainMode() && c.Source.NodeFeedSocket != "" && (!filepath.IsAbs(c.Source.NodeFeedSocket) || !c.Indexer.AcquisitionQueue || !c.Indexer.StatePrefetch || c.Source.EraDir != "" || c.DeclaredMode()) {
		return fmt.Errorf("source.node_feed_socket requires an absolute path, full mode, acquisition_queue, state_prefetch and no era archive")
	}
	return nil
}

// validateRPCEndpoint checks the RPC endpoint.
func (c *Config) validateRPCEndpoint() error {
	// Validate RPC configuration (multichain mode reads each chain's
	// endpoint from its entry)
	if c.RPC.Endpoint == "" && !c.MultiChainMode() {
		return missing(KeyRPCEndpoint)
	}
	return nil
}

// validateRPC checks the RPC client settings.
func (c *Config) validateRPC() error {
	if c.RPC.RateLimit < 0 {
		return fmt.Errorf("rpc.rate_limit must not be negative")
	}
	for _, e := range c.RPC.FallbackEndpoints {
		if !strings.HasPrefix(e, "http://") && !strings.HasPrefix(e, "https://") {
			return fmt.Errorf("rpc.fallback_endpoints: %q is not an HTTP(S) URL", urlredact.URL(e))
		}
	}
	if c.RPC.WSEndpoint != "" && !strings.HasPrefix(c.RPC.WSEndpoint, "ws://") && !strings.HasPrefix(c.RPC.WSEndpoint, "wss://") {
		return fmt.Errorf("rpc.ws_endpoint: %q is not a WebSocket URL", urlredact.URL(c.RPC.WSEndpoint))
	}
	if c.RPC.Timeout <= 0 {
		return fmt.Errorf("RPC timeout must be positive")
	}
	return nil
}

// validateIngestPolicy checks the removed ingest paths, finality and mode.
func (c *Config) validateIngestPolicy() error {
	if isFalse(c.Indexer.AtomicBlock) || isFalse(c.Indexer.ProfileSource) {
		return fmt.Errorf("indexer.atomic_block: false and indexer.profile_source: false select ingest paths removed after v0.1.0; remove these settings (or run v0.1.0)")
	}
	switch c.Indexer.Finality {
	case "", "head", "finalized":
	case "confirmations":
		if c.Indexer.Confirmations == 0 {
			return fmt.Errorf("indexer.finality confirmations requires indexer.confirmations > 0")
		}
	default:
		return fmt.Errorf("invalid indexer.finality %q, must be one of: head, confirmations, finalized", c.Indexer.Finality)
	}
	switch c.Indexer.Mode {
	case "", ModeFull:
	case ModeDeclared:
	default:
		return fmt.Errorf("invalid indexer.mode %q, must be one of: full, declared", c.Indexer.Mode)
	}
	return nil
}

// validateDatabase checks the database.
func (c *Config) validateDatabase() error {
	// Validate database configuration
	switch c.Database.Driver {
	case "", DriverPebble:
		if c.Database.Path == "" {
			return missing(KeyDatabasePath)
		}
		if c.Database.CacheMB < 0 {
			return fmt.Errorf("database.cache_mb cannot be negative")
		}
	case DriverPostgres:
		if c.Database.Postgres.DSN == "" {
			return fmt.Errorf("database.postgres.dsn is required with database.driver %s", DriverPostgres)
		}
		if c.Database.Postgres.MaxConns < 0 {
			return fmt.Errorf("database.postgres.max_conns cannot be negative")
		}
	default:
		return fmt.Errorf("invalid database.driver %q, must be one of: %s, %s", c.Database.Driver, DriverPebble, DriverPostgres)
	}
	return nil
}

// validateNotifications checks the notification limits.
func (c *Config) validateNotifications() error {
	if c.Notifications.MaxSettingsPerOwner < 0 {
		return fmt.Errorf("notifications.max_settings_per_owner cannot be negative (0 removes the limit)")
	}
	if c.Notifications.MaxStreamsPerOwner < 0 {
		return fmt.Errorf("notifications.max_streams_per_owner cannot be negative")
	}
	if c.Notifications.DestinationRateLimit < 0 || c.Notifications.DestinationBurst < 0 {
		return fmt.Errorf("notifications.destination_rate_limit and destination_burst cannot be negative (a rate of 0 removes the cap)")
	}
	return nil
}

// validateLog checks logging.
func (c *Config) validateLog() error {
	// Validate log configuration
	validLogLevels := map[string]bool{
		"debug": true,
		"info":  true,
		"warn":  true,
		"error": true,
	}
	if !validLogLevels[c.Log.Level] {
		return fmt.Errorf("invalid log level %q, must be one of: debug, info, warn, error", c.Log.Level)
	}

	validLogFormats := map[string]bool{
		"json":    true,
		"console": true,
	}
	if !validLogFormats[c.Log.Format] {
		return fmt.Errorf("invalid log format %q, must be one of: json, console", c.Log.Format)
	}
	return nil
}

// validateIndexer checks the ingest pipeline limits.
func (c *Config) validateIndexer() error {
	// Validate indexer configuration
	if c.Indexer.QueueBlocks < 0 || c.Indexer.QueueBlocks > maxQueueBlocks || c.Indexer.QueueMaxBytes < 0 {
		return fmt.Errorf("invalid acquisition queue limits")
	}
	if c.Indexer.AcquisitionQueue && !c.Indexer.StatePrefetch {
		return fmt.Errorf("acquisition_queue requires state_prefetch")
	}
	if c.Indexer.StateBatchSize < 0 || c.Indexer.StateBatchSize > 64 {
		return fmt.Errorf("state_batch_size must be between 1 and 64 (0 defaults to 1)")
	}
	if c.Indexer.StateWorkers < 0 {
		return fmt.Errorf("state worker count must be positive")
	}
	if c.Indexer.StateMaxBytes < 0 {
		return fmt.Errorf("state_max_bytes must be positive")
	}
	if c.Indexer.Workers <= 0 {
		return fmt.Errorf("worker count must be positive")
	}
	if c.Indexer.ChunkSize <= 0 {
		return fmt.Errorf("chunk size must be positive")
	}
	return nil
}

// validateEventBus checks the event bus.
func (c *Config) validateEventBus() error {
	// Validate EventBus configuration
	validEventBusTypes := map[string]bool{
		"local":  true,
		"redis":  true,
		"kafka":  true,
		"hybrid": true,
	}
	if !validEventBusTypes[c.EventBus.Type] {
		return fmt.Errorf("invalid eventbus type %q, must be one of: local, redis, kafka, hybrid", c.EventBus.Type)
	}
	if c.EventBus.PublishBufferSize <= 0 {
		return fmt.Errorf("eventbus publish buffer size must be positive")
	}
	if c.EventBus.HistorySize < 0 {
		return fmt.Errorf("eventbus history size cannot be negative")
	}
	return nil
}

// validateNode checks the node role.
func (c *Config) validateNode() error {
	// Validate Node configuration
	switch c.NodeRole() {
	case RoleAll, RoleIngest:
	case RoleAPI:
		// Pebble locks its directory even when opened read-only, so only
		// a database other processes can open serves an API process.
		if c.Database.Driver != DriverPostgres {
			return fmt.Errorf("node.role %s needs database.driver %s: the indexing process holds a Pebble database alone", RoleAPI, DriverPostgres)
		}
	default:
		return fmt.Errorf("invalid node role %q, must be one of: %s, %s, %s", c.Node.Role, RoleAll, RoleIngest, RoleAPI)
	}
	if c.NodeRole() != RoleAll && c.MultiChainMode() {
		return fmt.Errorf("node.role %s is not supported in multi-chain mode yet; use %s", c.Node.Role, RoleAll)
	}
	return nil
}

// validateAPISelection refuses a configuration whose only enabled API is the
// removed /ws event hub: it would serve nothing. An ingest process serves no
// API whatever these settings say.
func (c *Config) validateAPISelection() error {
	a := c.API
	if !a.Enabled || c.NodeRole() == RoleIngest || !a.EnableWebSocket || a.EnableGraphQL || a.EnableJSONRPC || a.EnableREST {
		return nil
	}
	return fmt.Errorf("api.enable_websocket enables nothing (the /ws event hub was removed) and no other API is enabled: " +
		"enable api.enable_graphql (GraphQL subscriptions are served at /graphql/ws), api.enable_jsonrpc or api.enable_rest")
}

// UnsupportedSettings lists settings that are read but have no effect yet,
// so startup can warn instead of silently ignoring them.
func (c *Config) UnsupportedSettings() []string {
	var out []string
	if c.EventBus.Type != "" && c.EventBus.Type != "local" {
		out = append(out, fmt.Sprintf("eventbus.type=%q is not wired; the in-process event bus is used (node.priority is ignored too)", c.EventBus.Type))
	}
	if c.EventBus.Redis != nil {
		out = append(out, "eventbus.redis is ignored: the Redis event bus was removed; remove the section")
	}
	if c.EventBus.Kafka != nil {
		out = append(out, "eventbus.kafka is ignored: the Kafka event bus was removed; remove the section")
	}
	for _, prefix := range legacyEventBusEnvPrefixes {
		if names := c.legacyEnvNames(prefix); len(names) > 0 {
			out = append(out, strings.Join(names, ", ")+" are ignored: the Redis and Kafka event buses were removed")
		}
	}
	if c.Watchlist.Enabled {
		out = append(out, "watchlist.enabled has no effect: the watchlist was removed after v0.1.0")
	}
	if c.Resilience.Enabled {
		out = append(out, "resilience.enabled has no effect: WebSocket resilience was removed after v0.1.0")
	}
	if c.API.EnableWebSocket {
		out = append(out, "api.enable_websocket has no effect: the /ws event hub was removed; subscribe with GraphQL at /graphql/ws and remove the setting")
	}
	if len(c.AccountAbstraction.EntryPointAddresses) > 0 {
		out = append(out, "account_abstraction.entry_point_addresses is not supported; name EntryPoints with their versions in features.aa.erc4337.entry_points")
	}
	if c.MultiChainMode() {
		ignored := []struct {
			name string
			set  bool
		}{
			{KeyRPCEndpoint, c.RPC.Endpoint != ""},
			{"rpc.fallback_endpoints", len(c.RPC.FallbackEndpoints) > 0}, // per chain: multichain.chains[].fallback_endpoints
			{"rpc.ws_endpoint", c.RPC.WSEndpoint != ""},
			{"rpc.record_dir", c.RPC.RecordDir != ""},
			{"source.era_dir", c.Source.EraDir != ""},
			{"source.node_feed_socket", c.Source.NodeFeedSocket != ""}, // per chain: multichain.chains[].node_feed_socket
			{"verifier.enabled", c.Verifier.Enabled},
		}
		for _, setting := range ignored {
			if setting.set {
				out = append(out, setting.name+" has no effect in multichain mode: chains are configured by their multichain.chains entries")
			}
		}
	}
	return out
}
