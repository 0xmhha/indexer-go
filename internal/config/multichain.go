package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/feed"
)

// MultiChainConfig holds configuration for multi-chain support
type MultiChainConfig struct {
	// Enabled indicates whether multi-chain mode is active
	Enabled bool `yaml:"enabled"`
	// Chains is the list of chain configurations
	Chains []ChainConfig `yaml:"chains"`
	// HealthCheckInterval is how often to check chain health
	HealthCheckInterval time.Duration `yaml:"health_check_interval"`
	// MaxUnhealthyDuration is how long a chain can be unhealthy before stopping
	MaxUnhealthyDuration time.Duration `yaml:"max_unhealthy_duration"`
	// AutoRestart indicates whether to automatically restart failed chains
	AutoRestart bool `yaml:"auto_restart"`
	// AutoRestartDelay is the delay before auto-restarting a failed chain
	AutoRestartDelay time.Duration `yaml:"auto_restart_delay"`
}

// ChainConfig defines the configuration for a single blockchain connection:
// an entry of multichain.chains, which the multichain manager runs as it
// is. It has no JSON form: the API serves the fields it chooses through
// its own response type, so a new field is not served by default.
type ChainConfig struct {
	Feed           *feed.Config `yaml:"feed,omitempty"`
	NodeFeedSocket string       `yaml:"node_feed_socket,omitempty"`
	CoalesceReads  *bool        `yaml:"coalesce_reads,omitempty"`
	// ID is a unique identifier for this chain instance
	ID string `yaml:"id"`
	// Name is a human-readable name for the chain
	Name string `yaml:"name"`
	// RPCEndpoint is the HTTP(S) JSON-RPC endpoint URL
	RPCEndpoint string `yaml:"rpc_endpoint"`
	// WSEndpoint is the optional WebSocket endpoint URL
	WSEndpoint string `yaml:"ws_endpoint,omitempty"`
	// FallbackEndpoints are further HTTP(S) JSON-RPC URLs of the chain;
	// calls fail over to them in order, as rpc.fallback_endpoints does in
	// single-chain mode.
	FallbackEndpoints []string `yaml:"fallback_endpoints,omitempty"`
	// ChainID is the numeric chain ID
	ChainID uint64 `yaml:"chain_id"`
	// AdapterType names a registered chain profile or alias, or "auto" for detection.
	AdapterType string `yaml:"adapter_type"`
	// StartHeight is the block height to start indexing from
	StartHeight uint64 `yaml:"start_height"`
	// Enabled indicates whether this chain should be active
	Enabled bool `yaml:"enabled"`
	// Workers is the number of concurrent fetch workers
	Workers int `yaml:"workers,omitempty"`
	// StatePrefetch overrides indexer.state_prefetch for this chain.
	StatePrefetch    *bool  `yaml:"state_prefetch,omitempty"`
	StateBatchSize   *int   `yaml:"state_batch_size,omitempty"`
	AcquisitionQueue *bool  `yaml:"acquisition_queue,omitempty"`
	QueueBlocks      *int   `yaml:"queue_blocks,omitempty"`
	QueueMaxBytes    *int64 `yaml:"queue_max_bytes,omitempty"`
	// BatchSize is the number of blocks to fetch per batch
	BatchSize int `yaml:"batch_size,omitempty"`
	// RPCTimeout is the timeout for RPC calls
	RPCTimeout time.Duration `yaml:"rpc_timeout,omitempty"`
	// Features are the chain's own feature sections, in the form of the
	// top-level features: a section here replaces the top-level one for
	// this chain (its enabled, when given, too), so each chain can
	// declare its own records sources and tables.
	Features map[string]FeatureConfig `yaml:"features,omitempty"`
}

// MultiChainMode reports whether the indexer runs the chains listed in
// multichain.chains, each indexed into its own database under
// <database.path>/chains/<id> (refactoring plan R2-8).
func (c *Config) MultiChainMode() bool {
	return c.MultiChain.Enabled && len(c.MultiChain.Chains) > 0
}

// Defaults the multichain manager gives a chain entry that leaves them zero.
const (
	DefaultChainWorkers    = 4
	DefaultChainBatchSize  = 100
	DefaultChainRPCTimeout = 30 * time.Second
)

// maxQueueBlocks is the largest acquisition queue, in blocks.
const maxQueueBlocks = 65536

// chainIDPattern is the form of a chain id. The id names the chain's
// database directory (<database.path>/chains/<id>) and appears in API paths
// (/chains/<id>/graphql), so it cannot contain path separators or start
// with a dot.
var chainIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidChainID reports whether id is a valid chain id.
func ValidChainID(id string) bool { return chainIDPattern.MatchString(id) }

// invalidQueueLimits reports whether the entry's acquisition queue
// overrides are out of range.
func (c *ChainConfig) invalidQueueLimits() bool {
	return c.QueueBlocks != nil && (*c.QueueBlocks < 0 || *c.QueueBlocks > maxQueueBlocks) || c.QueueMaxBytes != nil && *c.QueueMaxBytes < 0
}

// Validate checks one chain entry as the multichain manager registers it,
// and fills the defaults of its adapter type, workers, batch size and RPC
// timeout in place. Config.Validate checks the entries of a configuration
// file first, against the shared settings.
func (c *ChainConfig) Validate() error {
	if c.invalidQueueLimits() {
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

	if c.Workers <= 0 {
		c.Workers = DefaultChainWorkers
	}
	if c.BatchSize <= 0 {
		c.BatchSize = DefaultChainBatchSize
	}
	if c.RPCTimeout <= 0 {
		c.RPCTimeout = DefaultChainRPCTimeout
	}
	return nil
}

// validateMultiChain checks the chain entries of multichain mode.
func (c *Config) validateMultiChain() error {
	if !c.MultiChainMode() {
		return nil
	}
	seen := map[string]bool{}
	for i, ch := range c.MultiChain.Chains {
		if ch.invalidQueueLimits() {
			return fmt.Errorf("multichain.chains[%d]: invalid acquisition queue limits", i)
		}
		queued, prepared := c.Indexer.AcquisitionQueue, c.Indexer.StatePrefetch
		if ch.AcquisitionQueue != nil {
			queued = *ch.AcquisitionQueue
		}
		if ch.StatePrefetch != nil {
			prepared = *ch.StatePrefetch
		}
		if queued && !prepared {
			return fmt.Errorf("multichain.chains[%d]: acquisition_queue requires state_prefetch", i)
		}
		if ch.NodeFeedSocket != "" && (!filepath.IsAbs(ch.NodeFeedSocket) || !queued || !prepared || c.DeclaredMode()) {
			return fmt.Errorf("multichain.chains[%d]: node_feed_socket requires an absolute path, full mode, acquisition_queue and state_prefetch", i)
		}
		if !ValidChainID(ch.ID) {
			return fmt.Errorf("multichain.chains[%d]: invalid id %q: use letters, digits, '.', '_' and '-', starting with a letter or digit", i, ch.ID)
		}
		if seen[ch.ID] {
			return fmt.Errorf("multichain.chains[%d]: duplicate id %q", i, ch.ID)
		}
		seen[ch.ID] = true
		if !strings.HasPrefix(ch.RPCEndpoint, "http://") && !strings.HasPrefix(ch.RPCEndpoint, "https://") {
			return fmt.Errorf("multichain.chains[%d] (%s): rpc_endpoint %q is not an HTTP(S) URL", i, ch.ID, urlredact.URL(ch.RPCEndpoint))
		}
		if ch.WSEndpoint != "" && !strings.HasPrefix(ch.WSEndpoint, "ws://") && !strings.HasPrefix(ch.WSEndpoint, "wss://") {
			return fmt.Errorf("multichain.chains[%d] (%s): ws_endpoint %q is not a WebSocket URL", i, ch.ID, urlredact.URL(ch.WSEndpoint))
		}
		for _, e := range ch.FallbackEndpoints {
			if !strings.HasPrefix(e, "http://") && !strings.HasPrefix(e, "https://") {
				return fmt.Errorf("multichain.chains[%d] (%s): fallback_endpoints: %q is not an HTTP(S) URL", i, ch.ID, urlredact.URL(e))
			}
		}
	}
	return nil
}
