package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const mcpKey = "agent-key-0123456789abcdef01"

// mcpConfig is a configuration that serves /mcp.
func mcpConfig() *Config {
	cfg := NewConfig()
	cfg.RPC.Endpoint = "http://localhost:8545"
	cfg.Database.Driver = DriverPostgres
	cfg.Database.Postgres.DSN = "postgres://localhost/x"
	cfg.Node.Role = RoleAPI
	cfg.API.Enabled = true
	cfg.API.Keys = map[string]string{"agent": mcpKey}
	cfg.API.KeyScopes = map[string][]string{"agent": {"agent_read"}}
	cfg.MCP.Enabled = true
	return cfg
}

func TestMCPSettings(t *testing.T) {
	require.Equal(t, MCPConfig{CallsPerMinute: 60, ConcurrentCalls: 2, MaxAnswerBytes: 65536}, NewConfig().MCP, "off by default")
	require.NoError(t, mcpConfig().Validate())

	cases := []struct {
		name string
		set  func(*Config)
		want string // "" is accepted
	}{
		{"highest quotas", func(c *Config) {
			c.MCP = MCPConfig{Enabled: true, CallsPerMinute: 600, ConcurrentCalls: 8, MaxAnswerBytes: 65536}
		}, ""},
		{"smallest answer", func(c *Config) { c.MCP.MaxAnswerBytes = 4096 }, ""},
		{"calls over the bound", func(c *Config) { c.MCP.CallsPerMinute = 601 }, "mcp.calls_per_minute"},
		{"negative calls", func(c *Config) { c.MCP.CallsPerMinute = -1 }, "mcp.calls_per_minute"},
		{"concurrent over the bound", func(c *Config) { c.MCP.ConcurrentCalls = 9 }, "mcp.concurrent_calls"},
		{"negative concurrent", func(c *Config) { c.MCP.ConcurrentCalls = -1 }, "mcp.concurrent_calls"},
		{"answer over the bound", func(c *Config) { c.MCP.MaxAnswerBytes = 65537 }, "mcp.max_answer_bytes"},
		{"answer too small", func(c *Config) { c.MCP.MaxAnswerBytes = 4095 }, "mcp.max_answer_bytes"},
		{"over the bound while off", func(c *Config) { c.MCP.Enabled, c.MCP.CallsPerMinute = false, 601 }, "mcp.calls_per_minute"},
		{"role all", func(c *Config) { c.Node.Role = RoleAll }, "node.role api"},
		{"role ingest", func(c *Config) { c.Node.Role = RoleIngest }, "node.role api"},
		{"multichain", func(c *Config) {
			c.Node.Role = RoleAll
			c.MultiChain.Enabled = true
			c.MultiChain.Chains = []ChainConfig{{ID: "a", Name: "a", RPCEndpoint: "http://localhost:1", ChainID: 1, Enabled: true}}
		}, "node.role api"},
		{"declared mode", func(c *Config) { c.Indexer.Mode = ModeDeclared }, "indexer.mode declared"},
		{"API off", func(c *Config) { c.API.Enabled = false }, "api.enabled"},
		{"no keys", func(c *Config) { c.API.Keys, c.API.KeyScopes = nil, nil }, "agent_read"},
		{"no scoped key", func(c *Config) { c.API.KeyScopes = map[string][]string{"agent": {"ops_admin"}} }, "agent_read"},
		{"key without an entry", func(c *Config) { c.API.KeyScopes = nil }, "agent_read"},
		{"off needs nothing", func(c *Config) { c.MCP.Enabled, c.Node.Role, c.API.Keys, c.API.KeyScopes = false, RoleAll, nil, nil }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mcpConfig()
			tc.set(cfg)
			err := cfg.Validate()
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
		})
	}
}

// The section is read strictly, and a quota over its bound is not lowered.
func TestMCPSection(t *testing.T) {
	cfg := NewConfig()
	require.NoError(t, DecodeStrict([]byte("mcp:\n  enabled: true\n  calls_per_minute: 601\n  concurrent_calls: 3\n"), cfg))
	require.Equal(t, MCPConfig{Enabled: true, CallsPerMinute: 601, ConcurrentCalls: 3, MaxAnswerBytes: 65536}, cfg.MCP)
	require.ErrorContains(t, DecodeStrict([]byte("mcp:\n  calls: 1\n"), NewConfig()), "mcp: unknown setting")
}
