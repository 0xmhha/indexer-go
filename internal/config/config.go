package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/pkg/window"
	"gopkg.in/yaml.v3"
)

// Config holds all configuration for the indexer
type Config struct {
	WindowStorage      window.Layout            `yaml:"window_storage,omitempty"`
	RPC                RPCConfig                `yaml:"rpc"`
	Source             SourceConfig             `yaml:"source"`
	Database           DatabaseConfig           `yaml:"database"`
	Log                LogConfig                `yaml:"log"`
	Indexer            IndexerConfig            `yaml:"indexer"`
	API                APIConfig                `yaml:"api"`
	MCP                MCPConfig                `yaml:"mcp"`
	SystemContracts    SystemContractsConfig    `yaml:"system_contracts"`
	MultiChain         MultiChainConfig         `yaml:"multichain"`
	Watchlist          WatchlistConfig          `yaml:"watchlist"`
	Resilience         ResilienceConfig         `yaml:"resilience"`
	Notifications      NotificationsConfig      `yaml:"notifications"`
	EventBus           EventBusConfig           `yaml:"eventbus"`
	Node               NodeConfig               `yaml:"node"`
	Verifier           VerifierConfig           `yaml:"verifier"`
	AccountAbstraction AccountAbstractionConfig `yaml:"account_abstraction"`
	// Operations is the capacity halt and its latch (internal/opsguard).
	Operations opsguard.Config `yaml:"operations,omitempty"`
	// Features turns registered features on or off (pkg/feature). Features
	// not listed keep the chain profile's default.
	Features map[string]FeatureConfig `yaml:"features"`

	// legacyEventBusEnv names the set environment variables of the removed
	// Redis and Kafka event bus settings (names only, never values).
	legacyEventBusEnv []string
}

// FeatureConfig configures one feature: enabled, and the feature's own
// settings, which the feature reads from its section (FeatureSettings).
type FeatureConfig struct {
	Enabled *bool `yaml:"enabled"`

	settings yaml.Node // the whole section as written
}

// UnmarshalYAML keeps the section for the feature's own settings.
func (f *FeatureConfig) UnmarshalYAML(n *yaml.Node) error {
	var plain struct {
		Enabled *bool `yaml:"enabled"`
	}
	if err := n.Decode(&plain); err != nil {
		return err
	}
	f.Enabled, f.settings = plain.Enabled, *n
	return nil
}

// SetFeatureSettings sets the settings of a feature as if its section held
// settings (a struct with yaml tags), keeping whether it is enabled.
func (c *Config) SetFeatureSettings(name string, settings any) error {
	var node yaml.Node
	if err := node.Encode(settings); err != nil {
		return fmt.Errorf("features.%s: %w", name, err)
	}
	if c.Features == nil {
		c.Features = map[string]FeatureConfig{}
	}
	fc := c.Features[name]
	fc.settings = node
	c.Features[name] = fc
	return nil
}

// FeatureSettings decodes the section of a feature into into (a pointer to
// the feature's settings struct); a feature without a section leaves into
// as it is. Keys the struct does not name are an error, so a misspelled
// setting is not silently ignored ("enabled" is always allowed).
func (c *Config) FeatureSettings(name string, into any) error {
	fc, ok := c.Features[name]
	if !ok || fc.settings.Kind == 0 {
		return nil
	}
	node := fc.settings
	if node.Kind == yaml.MappingNode {
		// Leave out "enabled", which is not the feature's.
		trimmed := node
		trimmed.Content = nil
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value != "enabled" {
				trimmed.Content = append(trimmed.Content, node.Content[i], node.Content[i+1])
			}
		}
		node = trimmed
	}
	data, err := yaml.Marshal(&node)
	if err != nil {
		return fmt.Errorf("features.%s: %w", name, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(into); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("features.%s: %w", name, err)
	}
	return nil
}

// FeatureOverrides returns the features explicitly turned on (true) or off
// (false) by the configuration.
func (c *Config) FeatureOverrides() map[string]bool {
	out := map[string]bool{}
	for name, fc := range c.Features {
		if fc.Enabled != nil {
			out[name] = *fc.Enabled
		}
	}
	return out
}

// NewConfig creates a new Config with default values
func NewConfig() *Config {
	cfg := &Config{}
	cfg.SetDefaults()
	// Account abstraction indexing is on unless a config file sets
	// account_abstraction.enabled: false. This is set here, not in
	// SetDefaults, because SetDefaults runs again after the file is loaded
	// and cannot tell an omitted bool from an explicit false.
	cfg.AccountAbstraction.Enabled = true
	// Same reasoning: atomic block indexing is the default, and an explicit
	// false in the file or INDEXER_ATOMIC_BLOCK=false selects the legacy path.
	cfg.Indexer.OrphanRetention = 1000
	// Likewise a key may hold 100 notification settings unless a file sets
	// notifications.max_settings_per_owner (0 removes the limit).
	cfg.Notifications.MaxSettingsPerOwner = 100
	cfg.Notifications.MaxStreamsPerOwner = 4
	cfg.Notifications.DestinationRateLimit = 10
	cfg.Notifications.DestinationBurst = 20
	// Likewise the outbox is on unless a file or INDEXER_EVENTBUS_OUTBOX
	// turns it off, and an explicit 0 keeps every outbox entry.
	cfg.EventBus.Outbox = true
	cfg.EventBus.OutboxRetention = constants.DefaultOutboxRetention
	// WebSocket keep-alive pings keep idle subscribers connected; it can be
	// disabled with api.enable_websocket_keepalive: false.
	cfg.API.EnableWebSocketKeepAlive = true
	// The subscription engine is on unless a file or
	// INDEXER_API_SUBSCRIPTION_ENGINE turns it off.
	cfg.API.SubscriptionEngine = true
	cfg.API.SubscriptionMaxCatchUpReads = constants.DefaultSubscriptionMaxCatchUpReads
	// The REST API is on unless a file or INDEXER_API_REST turns it off.
	cfg.API.EnableREST = true
	// Likewise the API's rate limit and GraphQL bounds are on unless a file
	// or the environment turns them off (enabled: false, a bound of 0).
	cfg.API.RateLimit = APIRateLimitConfig{
		Enabled:   true,
		PerSecond: constants.DefaultRateLimitPerSecond,
		Burst:     constants.DefaultRateLimitBurst,
	}
	cfg.API.GraphQL = APIGraphQLConfig{
		MaxDepth:         constants.DefaultGraphQLMaxDepth,
		MaxComplexity:    constants.DefaultGraphQLMaxComplexity,
		MaxExecutionTime: constants.DefaultGraphQLMaxExecutionTime,
	}
	cfg.API.JSONRPC = APIJSONRPCConfig{
		MaxFiltersPerClient: constants.DefaultJSONRPCMaxFiltersPerClient,
		MaxExecutionTime:    constants.DefaultJSONRPCMaxExecutionTime,
	}
	cfg.API.MaxOffset = constants.DefaultMaxOffset
	cfg.API.MaxConcurrentStatistics = constants.DefaultMaxConcurrentStatistics
	return cfg
}

// LoadFromFile loads configuration from a YAML file. The file may be a
// symbolic link; its keys are strict (DecodeStrict).
func (c *Config) LoadFromFile(filename string) error {
	data, err := readFile(filename)
	if err != nil {
		return err
	}
	return DecodeStrict(data, c)
}

// Load is a convenience method that loads configuration in the following order:
// 1. Set defaults
// 2. Load from file (if provided)
// 3. Load from environment variables (override file)
// 4. Validate
func Load(configFile string) (*Config, error) {
	cfg, err := LoadUnvalidated(configFile)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// LoadUnvalidated loads defaults, the config file and environment variables
// without validating, so that command-line flags can still supply required
// values before Validate runs.
func LoadUnvalidated(configFile string) (*Config, error) {
	cfg := NewConfig()

	// Load from file if provided
	if configFile != "" {
		if err := cfg.LoadFromFile(configFile); err != nil {
			return nil, fmt.Errorf("failed to load config file: %w", err)
		}
	}

	// Load from environment variables (override file)
	if err := cfg.LoadFromEnv(); err != nil {
		return nil, fmt.Errorf("failed to load config from environment: %w", err)
	}

	// Set defaults for any missing values
	cfg.SetDefaults()

	return cfg, nil
}
