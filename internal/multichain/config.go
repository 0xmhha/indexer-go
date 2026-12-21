package multichain

import (
	"errors"
	"fmt"
	"time"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/chains"
)

// ChainConfig is the configuration of one chain: an entry of
// multichain.chains, defined by internal/config.
type ChainConfig = config.ChainConfig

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
		AdapterType: chains.DetectName,
		StartHeight: 0,
		Enabled:     true,
		Workers:     config.DefaultChainWorkers,
		BatchSize:   config.DefaultChainBatchSize,
		RPCTimeout:  config.DefaultChainRPCTimeout,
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
