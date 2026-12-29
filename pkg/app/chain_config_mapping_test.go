package app

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/feed"
)

// fullChainEntry is a multichain entry that sets every field.
func fullChainEntry() config.ChainConfig {
	on, off := true, false
	blocks, bytes, batch := 128, int64(1<<20), 8
	return config.ChainConfig{
		Feed:              &feed.Config{Module: "fake-module", Window: "fake-window"},
		NodeFeedSocket:    "/fake/node-feed.sock",
		CoalesceReads:     &on,
		ID:                "fake-chain",
		Name:              "Fake Chain",
		RPCEndpoint:       "http://127.0.0.1:1/fake-key",
		WSEndpoint:        "ws://127.0.0.1:2",
		FallbackEndpoints: []string{"http://127.0.0.1:3"},
		ChainID:           4242,
		AdapterType:       "evm",
		StartHeight:       7,
		Enabled:           true,
		Workers:           3,
		StatePrefetch:     &off,
		StateBatchSize:    &batch,
		AcquisitionQueue:  &on,
		QueueBlocks:       &blocks,
		QueueMaxBytes:     &bytes,
		BatchSize:         9,
		RPCTimeout:        11 * time.Second,
		Features:          map[string]config.FeatureConfig{"records": {Enabled: &on}},
	}
}

// defaultedChainEntry is a multichain entry that leaves every optional field
// to the defaults.
func defaultedChainEntry() config.ChainConfig {
	return config.ChainConfig{ID: "defaulted", Name: "Defaulted", RPCEndpoint: "http://127.0.0.1:4", ChainID: 1, Enabled: true}
}

// mappingConfig is the shared configuration of the mapping tests: its
// defaults differ from every value of fullChainEntry.
func mappingConfig() *config.Config {
	off := false
	cfg := config.NewConfig()
	cfg.Indexer.Workers = 21
	cfg.Indexer.ChunkSize = 22
	cfg.RPC.Timeout = 23 * time.Second
	cfg.Features = map[string]config.FeatureConfig{"records": {Enabled: &off}, "address.index": {Enabled: &off}}
	cfg.MultiChain = config.MultiChainConfig{
		Enabled:              true,
		Chains:               []config.ChainConfig{fullChainEntry(), defaultedChainEntry()},
		HealthCheckInterval:  time.Second,
		MaxUnhealthyDuration: time.Minute,
		AutoRestartDelay:     time.Second,
	}
	return cfg
}

// managedChains returns the chain configurations a manager of cfg starts:
// those of the manager configuration, with the defaults the manager fills in
// place when it validates them.
func managedChains(t *testing.T, cfg *config.Config) []config.ChainConfig {
	t.Helper()
	mc := newManagerConfig(cfg)
	require.NoError(t, mc.Validate())
	return mc.Chains
}

// TestNewManagerConfig: the manager configuration carries the multichain
// settings, and its chains are copies with the shared workers, batch size and
// RPC timeout where an entry leaves them zero.
func TestNewManagerConfig(t *testing.T) {
	cfg := mappingConfig()
	cfg.MultiChain.AutoRestart = true

	defaulted := defaultedChainEntry()
	defaulted.Workers, defaulted.BatchSize, defaulted.RPCTimeout = 21, 22, 23*time.Second
	require.Equal(t, &multichain.ManagerConfig{
		Enabled:              true,
		Chains:               []config.ChainConfig{fullChainEntry(), defaulted},
		HealthCheckInterval:  time.Second,
		MaxUnhealthyDuration: time.Minute,
		AutoRestart:          true,
		AutoRestartDelay:     time.Second,
	}, newManagerConfig(cfg))
	require.Equal(t, []config.ChainConfig{fullChainEntry(), defaultedChainEntry()}, cfg.MultiChain.Chains,
		"the shared configuration is not changed")
}

// TestMultiChainManagerChainConfigs: the manager starts each configured
// chain with every field of its entry; workers, batch size and RPC timeout
// left zero take the shared settings, and the configuration's entries are
// not changed.
func TestMultiChainManagerChainConfigs(t *testing.T) {
	v := reflect.ValueOf(fullChainEntry())
	for i := range v.NumField() {
		require.False(t, v.Field(i).IsZero(), "fullChainEntry must set %s", v.Type().Field(i).Name)
	}

	cfg := mappingConfig()
	a := &App{config: cfg, logger: zap.NewNop()}
	require.NoError(t, a.initMultiChain())
	got := managedChains(t, cfg)
	require.Len(t, got, 2)

	defaulted := map[string]any{
		"Workers":     21,
		"BatchSize":   22,
		"RPCTimeout":  23 * time.Second,
		"AdapterType": chains.DetectName,
	}
	for i, entry := range []config.ChainConfig{fullChainEntry(), defaultedChainEntry()} {
		gv, ev := reflect.ValueOf(got[i]), reflect.ValueOf(entry)
		carried := map[string]bool{}
		for j := range gv.NumField() {
			name := gv.Type().Field(j).Name
			carried[name] = true
			want := ev.FieldByName(name)
			require.True(t, want.IsValid(), "managed field %s is not a configuration field", name)
			if d, ok := defaulted[name]; ok && i == 1 {
				require.Equal(t, d, gv.Field(j).Interface(), "%s %s", entry.ID, name)
				continue
			}
			require.Equal(t, want.Interface(), gv.Field(j).Interface(), "%s %s", entry.ID, name)
		}
		for j := range ev.NumField() {
			name := ev.Type().Field(j).Name
			require.True(t, carried[name], "field %s does not reach the manager", name)
		}
	}
	require.Equal(t, []config.ChainConfig{fullChainEntry(), defaultedChainEntry()}, cfg.MultiChain.Chains,
		"the manager fills defaults in its own copies")
}

// TestChainAppConfigMapsEveryChainField: each field of a chain entry sets
// the matching setting of the chain's App, or is used outside it; a new
// field fails the test until it is placed in one of the lists.
func TestChainAppConfigMapsEveryChainField(t *testing.T) {
	cfg := mappingConfig()
	a := &App{config: cfg, logger: zap.NewNop()}
	require.NoError(t, a.initMultiChain())
	cc := managedChains(t, cfg)[0]
	entry := cfg.MultiChain.Chains[0]
	child := a.newSupervisor().chainAppConfig(&cc)

	mapped := map[string]func(){
		"Feed": func() {
			require.Equal(t, entry.Feed, child.Source.Feed)
			require.NotSame(t, entry.Feed, child.Source.Feed, "a chain has its own copy")
		},
		"NodeFeedSocket":    func() { require.Equal(t, entry.NodeFeedSocket, child.Source.NodeFeedSocket) },
		"CoalesceReads":     func() { require.Equal(t, *entry.CoalesceReads, child.RPC.CoalesceReads) },
		"ID":                func() { require.Equal(t, chainDatabase(cfg.Database, entry.ID), child.Database) },
		"RPCEndpoint":       func() { require.Equal(t, entry.RPCEndpoint, child.RPC.Endpoint) },
		"WSEndpoint":        func() { require.Equal(t, entry.WSEndpoint, child.RPC.WSEndpoint) },
		"FallbackEndpoints": func() { require.Equal(t, entry.FallbackEndpoints, child.RPC.FallbackEndpoints) },
		"StartHeight":       func() { require.Equal(t, entry.StartHeight, child.Indexer.StartHeight) },
		"Workers":           func() { require.Equal(t, entry.Workers, child.Indexer.Workers) },
		"StatePrefetch":     func() { require.Equal(t, *entry.StatePrefetch, child.Indexer.StatePrefetch) },
		"StateBatchSize":    func() { require.Equal(t, *entry.StateBatchSize, child.Indexer.StateBatchSize) },
		"AcquisitionQueue":  func() { require.Equal(t, *entry.AcquisitionQueue, child.Indexer.AcquisitionQueue) },
		"QueueBlocks":       func() { require.Equal(t, *entry.QueueBlocks, child.Indexer.QueueBlocks) },
		"QueueMaxBytes":     func() { require.Equal(t, *entry.QueueMaxBytes, child.Indexer.QueueMaxBytes) },
		"BatchSize":         func() { require.Equal(t, entry.BatchSize, child.Indexer.ChunkSize) },
		"RPCTimeout":        func() { require.Equal(t, entry.RPCTimeout, child.RPC.Timeout) },
		"Features": func() {
			require.Equal(t, chainFeatures(cfg.Features, entry.Features), child.Features)
			require.Equal(t, *entry.Features["records"].Enabled, *child.Features["records"].Enabled)
		},
	}
	// Used by the manager and newChainIndexer, not by the chain's App
	// configuration.
	elsewhere := []string{"Name", "ChainID", "AdapterType", "Enabled"}

	ct := reflect.TypeFor[config.ChainConfig]()
	for i := range ct.NumField() {
		name := ct.Field(i).Name
		if slices.Contains(elsewhere, name) {
			continue
		}
		check, ok := mapped[name]
		require.True(t, ok, "chain field %s is neither mapped nor listed as used elsewhere", name)
		check()
	}
	require.Equal(t, cfg.WindowStorage, child.WindowStorage, "a chain with a feed keeps the window storage")
	require.Equal(t, config.MultiChainConfig{}, child.MultiChain)
	require.False(t, child.API.Enabled)
	require.Equal(t, config.VerifierConfig{}, child.Verifier, "chains run no verifier")
}
