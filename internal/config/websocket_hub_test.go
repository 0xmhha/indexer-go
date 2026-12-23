package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestEnableWebSocketIsReported: api.enable_websocket named the removed /ws
// event hub. It is still read, is off by default, and only true is reported.
func TestEnableWebSocketIsReported(t *testing.T) {
	require.False(t, NewConfig().API.EnableWebSocket)
	require.Empty(t, NewConfig().UnsupportedSettings(), "defaults must not warn")

	base := "rpc:\n  endpoint: \"http://127.0.0.1:8545\"\ndatabase:\n  path: ./data\n"
	for _, tc := range []struct {
		name, yaml, env string
		reported        bool
	}{
		{name: "not set"},
		{name: "file true", yaml: "api:\n  enable_websocket: true\n", reported: true},
		{name: "file false", yaml: "api:\n  enable_websocket: false\n"},
		{name: "environment true", env: "true", reported: true},
		{name: "environment false", env: "false"},
		{name: "keepalive belongs to GraphQL", yaml: "api:\n  enable_websocket_keepalive: true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INDEXER_API_WEBSOCKET", tc.env)
			cfg, err := Load(writeConfig(t, base+tc.yaml))
			require.NoError(t, err)
			warnings := cfg.UnsupportedSettings()
			if !tc.reported {
				require.Empty(t, warnings)
				return
			}
			require.Len(t, warnings, 1)
			require.Contains(t, warnings[0], "api.enable_websocket")
			require.Contains(t, warnings[0], "/graphql/ws")
		})
	}
}

// TestValidateRefusesWebSocketAsTheOnlyAPI: with the hub gone such a
// configuration serves no API, and the refusal names the replacement.
func TestValidateRefusesWebSocketAsTheOnlyAPI(t *testing.T) {
	onlyWebSocket := func() *Config {
		cfg := NewConfig()
		cfg.RPC.Endpoint = "http://127.0.0.1:8545"
		cfg.Database.Path = "./data"
		cfg.API.Enabled = true
		cfg.API.EnableGraphQL, cfg.API.EnableJSONRPC, cfg.API.EnableREST = false, false, false
		cfg.API.EnableWebSocket = true
		return cfg
	}
	err := onlyWebSocket().Validate()
	require.ErrorContains(t, err, "api.enable_websocket")
	require.ErrorContains(t, err, "/graphql/ws")

	// Only an ingest process serves no API by role; the other modes are
	// refused like the default one.
	for name, change := range map[string]func(*Config){
		"api role": func(c *Config) {
			c.Node.Role = RoleAPI
			c.Database.Driver, c.Database.Postgres.DSN = DriverPostgres, "host=127.0.0.1 dbname=indexer"
		},
		"multichain": func(c *Config) {
			c.MultiChain.Enabled = true
			c.MultiChain.Chains = []ChainConfig{{ID: "a", RPCEndpoint: "http://127.0.0.1:8545", ChainID: 1}}
		},
		"declared mode": func(c *Config) { c.Indexer.Mode = ModeDeclared },
	} {
		cfg := onlyWebSocket()
		change(cfg)
		require.ErrorContains(t, cfg.Validate(), "api.enable_websocket", name)
		cfg.API.EnableGraphQL = true
		require.NoError(t, cfg.Validate(), name+" with GraphQL")
	}

	for name, change := range map[string]func(*Config){
		"graphql":       func(c *Config) { c.API.EnableGraphQL = true },
		"jsonrpc":       func(c *Config) { c.API.EnableJSONRPC = true },
		"rest":          func(c *Config) { c.API.EnableREST = true },
		"api off":       func(c *Config) { c.API.Enabled = false },
		"ingest role":   func(c *Config) { c.Node.Role = RoleIngest },
		"websocket off": func(c *Config) { c.API.EnableWebSocket = false },
	} {
		cfg := onlyWebSocket()
		change(cfg)
		require.NoError(t, cfg.Validate(), name)
	}
}
