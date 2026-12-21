package app

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// validConfigForMessages is a configuration ValidateConfig accepts; each
// case of TestValidateConfigMessages breaks one setting of it.
func validConfigForMessages() *config.Config {
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = "http://127.0.0.1:1"
	cfg.Database.Path = "/fake/indexer-db"
	return cfg
}

// TestValidateConfigMessages pins the message ValidateConfig returns for
// each setting the engine checks: the configuration's own rules run first,
// so where both check a setting the configuration's message is the one a
// user sees. Two-setting cases pin which check runs first.
func TestValidateConfigMessages(t *testing.T) {
	conflictingSchemas := func(c *config.Config) {
		c.RPC.Endpoint = ""
		c.Database.Driver = config.DriverPostgres
		c.Database.Postgres = config.PostgresConfig{DSN: "postgres://fake.invalid/indexer", Schema: "idx"}
		c.MultiChain = config.MultiChainConfig{Enabled: true, Chains: []config.ChainConfig{
			{ID: "x-1", Name: "x-1", RPCEndpoint: "http://127.0.0.1:1", ChainID: 1},
			{ID: "x.1", Name: "x.1", RPCEndpoint: "http://127.0.0.1:2", ChainID: 1},
		}}
	}
	for _, tc := range []struct {
		name   string
		mutate func(*config.Config)
		want   string
	}{
		{"valid", func(*config.Config) {}, ""},
		{"queue blocks", func(c *config.Config) { c.Indexer.QueueBlocks = -1 }, "invalid acquisition queue limits"},
		{"queue blocks over the cap", func(c *config.Config) { c.Indexer.QueueBlocks = 65537 }, "invalid acquisition queue limits"},
		{"queue bytes", func(c *config.Config) { c.Indexer.QueueMaxBytes = -1 }, "invalid acquisition queue limits"},
		{"acquisition queue without prefetch", func(c *config.Config) { c.Indexer.AcquisitionQueue, c.Indexer.StatePrefetch = true, false }, "acquisition_queue requires state_prefetch"},
		{"state batch size", func(c *config.Config) { c.Indexer.StateBatchSize = 65 }, "state_batch_size must be between 1 and 64 (0 defaults to 1)"},
		{"state workers", func(c *config.Config) { c.Indexer.StateWorkers = -1 }, "state worker count must be positive"},
		{"state max bytes", func(c *config.Config) { c.Indexer.StateMaxBytes = -1 }, "state_max_bytes must be positive"},
		{"rpc endpoint", func(c *config.Config) { c.RPC.Endpoint = "" }, "RPC endpoint is required"},
		{"database path", func(c *config.Config) { c.Database.Path = "" }, "database path is required"},
		{"schemas", conflictingSchemas, `chains "x-1" and "x.1" both map to PostgreSQL schema "idx_x_1"`},
		{"workers", func(c *config.Config) { c.Indexer.Workers = 0 }, "worker count must be positive"},
		{"chunk size", func(c *config.Config) { c.Indexer.ChunkSize = 0 }, "chunk size must be positive"},
		{"read-only", func(c *config.Config) { c.Database.ReadOnly = true }, "database.readonly is not supported: an API process opens the database read-only with node.role: api"},

		// Order: the configuration's rules, then the schemas, then read-only.
		{"workers before read-only", func(c *config.Config) { c.Indexer.Workers = 0; c.Database.ReadOnly = true }, "worker count must be positive"},
		{"rpc endpoint before database path", func(c *config.Config) { c.RPC.Endpoint = ""; c.Database.Path = "" }, "RPC endpoint is required"},
		{"database path before workers", func(c *config.Config) { c.Database.Path = ""; c.Indexer.Workers = 0 }, "database path is required"},
		{"schemas before read-only", func(c *config.Config) { conflictingSchemas(c); c.Database.ReadOnly = true }, `chains "x-1" and "x.1" both map to PostgreSQL schema "idx_x_1"`},
		{"chunk size before schemas", func(c *config.Config) { conflictingSchemas(c); c.Indexer.ChunkSize = 0 }, "chunk size must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfigForMessages()
			tc.mutate(cfg)
			err := ValidateConfig(cfg)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tc.want)
		})
	}
}
