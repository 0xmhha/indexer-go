package multichain

import (
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/feed"
)

// ChainConfig defines the configuration for a single blockchain connection.
type ChainConfig struct {
	Feed             *feed.Config `yaml:"feed,omitempty" json:"-"`
	NodeFeedSocket   string       `yaml:"node_feed_socket,omitempty" json:"-"`
	CoalesceReads    *bool        `yaml:"coalesce_reads,omitempty" json:"coalesceReads,omitempty"`
	AcquisitionQueue *bool        `yaml:"acquisition_queue,omitempty" json:"acquisitionQueue,omitempty"`
	QueueBlocks      *int         `yaml:"queue_blocks,omitempty" json:"queueBlocks,omitempty"`
	QueueMaxBytes    *int64       `yaml:"queue_max_bytes,omitempty" json:"queueMaxBytes,omitempty"`
	StatePrefetch    *bool        `yaml:"state_prefetch,omitempty" json:"statePrefetch,omitempty"`
	StateBatchSize   *int         `yaml:"state_batch_size,omitempty" json:"stateBatchSize,omitempty"`
	// ID is a unique identifier for this chain instance (e.g., "stableone-mainnet").
	ID string `yaml:"id" json:"id"`
	// Name is a human-readable name for the chain (e.g., "StableOne Mainnet").
	Name string `yaml:"name" json:"name"`
	// RPCEndpoint is the HTTP(S) JSON-RPC endpoint URL.
	RPCEndpoint string `yaml:"rpc_endpoint" json:"rpcEndpoint"`
	// WSEndpoint is the optional WebSocket endpoint URL for real-time subscriptions.
	WSEndpoint string `yaml:"ws_endpoint,omitempty" json:"wsEndpoint,omitempty"`
	// FallbackEndpoints are further HTTP(S) JSON-RPC URLs of the chain that
	// calls fail over to. They are not served by the API (URLs often carry
	// credentials).
	FallbackEndpoints []string `yaml:"fallback_endpoints,omitempty" json:"-"`
	// ChainID is the numeric chain ID (e.g., 1 for Ethereum mainnet).
	ChainID uint64 `yaml:"chain_id" json:"chainId"`
	// AdapterType names a registered chain profile or alias. Empty, "auto"
	// and the legacy "anvil" name select node detection.
	AdapterType string `yaml:"adapter_type" json:"adapterType"`
	// StartHeight is the block height to start indexing from (0 for genesis).
	StartHeight uint64 `yaml:"start_height" json:"startHeight"`
	// Enabled indicates whether this chain should be active.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Workers is the number of concurrent fetch workers (default: from global config).
	Workers int `yaml:"workers,omitempty" json:"workers,omitempty"`
	// BatchSize is the number of blocks to fetch per batch (default: from global config).
	BatchSize int `yaml:"batch_size,omitempty" json:"batchSize,omitempty"`
	// RPCTimeout is the timeout for RPC calls (default: 30s).
	RPCTimeout time.Duration `yaml:"rpc_timeout,omitempty" json:"rpcTimeout,omitempty"`
}

// ManagerConfig defines the configuration for the ChainManager.
type ManagerConfig struct {
	// Enabled indicates whether multi-chain mode is active.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Chains is the list of chain configurations.
	Chains []ChainConfig `yaml:"chains" json:"chains"`
	// HealthCheckInterval is how often to check chain health (default: 30s).
	HealthCheckInterval time.Duration `yaml:"health_check_interval,omitempty" json:"healthCheckInterval,omitempty"`
	// MaxUnhealthyDuration is how long a chain can be unhealthy before stopping (default: 5m).
	MaxUnhealthyDuration time.Duration `yaml:"max_unhealthy_duration,omitempty" json:"maxUnhealthyDuration,omitempty"`
	// AutoRestart indicates whether to automatically restart failed chains.
	AutoRestart bool `yaml:"auto_restart" json:"autoRestart"`
	// AutoRestartDelay is the delay before auto-restarting a failed chain (default: 30s).
	AutoRestartDelay time.Duration `yaml:"auto_restart_delay,omitempty" json:"autoRestartDelay,omitempty"`
}

// DefaultManagerConfig returns the default manager configuration.
func DefaultManagerConfig() *ManagerConfig {
	return &ManagerConfig{
		Enabled:              false,
		Chains:               []ChainConfig{},
		HealthCheckInterval:  30 * time.Second,
		MaxUnhealthyDuration: 5 * time.Minute,
		AutoRestart:          true,
		AutoRestartDelay:     30 * time.Second,
	}
}

// DefaultChainConfig returns a chain config with sensible defaults.
func DefaultChainConfig() *ChainConfig {
	return &ChainConfig{
		AdapterType: "auto",
		StartHeight: 0,
		Enabled:     true,
		Workers:     4,
		BatchSize:   100,
		RPCTimeout:  30 * time.Second,
	}
}

// Validate validates the manager configuration.
func (c *ManagerConfig) Validate() error {
	if !c.Enabled {
		return nil // Skip validation if disabled
	}

	if len(c.Chains) == 0 {
		return errors.New("multichain enabled but no chains configured")
	}

	// Check for duplicate chain IDs
	seenIDs := make(map[string]bool)
	for i := range c.Chains {
		// Index, not range value: Validate fills defaults in place.
		chain := &c.Chains[i]
		if err := chain.Validate(); err != nil {
			return fmt.Errorf("chain[%d] (%s): %w", i, chain.ID, err)
		}
		if seenIDs[chain.ID] {
			return fmt.Errorf("duplicate chain ID: %s", chain.ID)
		}
		seenIDs[chain.ID] = true
	}

	if c.HealthCheckInterval <= 0 {
		c.HealthCheckInterval = 30 * time.Second
	}

	if c.MaxUnhealthyDuration <= 0 {
		c.MaxUnhealthyDuration = 5 * time.Minute
	}

	if c.AutoRestartDelay <= 0 {
		c.AutoRestartDelay = 30 * time.Second
	}

	return nil
}

// Validate validates a single chain configuration.
func (c *ChainConfig) Validate() error {
	if c.QueueBlocks != nil && (*c.QueueBlocks < 0 || *c.QueueBlocks > 65536) || c.QueueMaxBytes != nil && *c.QueueMaxBytes < 0 {
		return errors.New("invalid acquisition queue limits")
	}

	if c.StateBatchSize != nil && (*c.StateBatchSize < 0 || *c.StateBatchSize > 64) {
		return errors.New("state_batch_size must be between 1 and 64 (0 defaults to 1)")
	}
	if c.ID == "" {
		return errors.New("id is required")
	}
	if !ValidChainID(c.ID) {
		return fmt.Errorf("invalid id %q: use letters, digits, '.', '_' and '-', starting with a letter or digit (it names the chain's database directory)", c.ID)
	}
	if c.Name == "" {
		return errors.New("name is required")
	}
	if c.RPCEndpoint == "" {
		return errors.New("rpc_endpoint is required")
	}
	if c.ChainID == 0 {
		return errors.New("chain_id is required")
	}

	if c.AdapterType == "" {
		c.AdapterType = chains.DetectName
	}
	// Match source selection without keeping a second list of profile names.
	// Applications register their profiles and aliases before assembly.
	if !chains.Selectable(c.AdapterType) {
		return fmt.Errorf("invalid adapter_type: %s (use auto, anvil, or a registered chain profile or alias)", c.AdapterType)
	}

	// Set defaults
	if c.Workers <= 0 {
		c.Workers = 4
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 100
	}
	if c.RPCTimeout <= 0 {
		c.RPCTimeout = 30 * time.Second
	}

	return nil
}

// GetEnabledChains returns only the enabled chain configurations.
func (c *ManagerConfig) GetEnabledChains() []ChainConfig {
	var enabled []ChainConfig
	for _, chain := range c.Chains {
		if chain.Enabled {
			enabled = append(enabled, chain)
		}
	}
	return enabled
}

// GetChainByID returns the chain configuration by its ID.
func (c *ManagerConfig) GetChainByID(id string) *ChainConfig {
	for i := range c.Chains {
		if c.Chains[i].ID == id {
			return &c.Chains[i]
		}
	}
	return nil
}

// chainIDPattern is the form of a chain id. The id names the chain's
// database directory (<database.path>/chains/<id>) and appears in API paths
// (/chains/<id>/graphql), so it cannot contain path separators or start
// with a dot.
var chainIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidChainID reports whether id is a valid chain id.
func ValidChainID(id string) bool { return chainIDPattern.MatchString(id) }
