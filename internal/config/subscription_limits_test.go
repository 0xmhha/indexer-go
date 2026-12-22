package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestConfigSubscriptionLimits: the GraphQL subscription limits are off by
// default, set by the file or the environment, and cannot be negative.
func TestConfigSubscriptionLimits(t *testing.T) {
	t.Run("off by default", func(t *testing.T) {
		g := NewConfig().API.GraphQL
		require.Zero(t, g.MaxSubscriptionConnections)
		require.Zero(t, g.MaxSubscriptionsPerConnection)
	})
	t.Run("yaml", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "c.yaml")
		yml := "api:\n  graphql:\n    max_subscription_connections: 500\n    max_subscriptions_per_connection: 20\n"
		require.NoError(t, os.WriteFile(path, []byte(yml), 0o600))
		cfg, err := LoadUnvalidated(path)
		require.NoError(t, err)
		require.Equal(t, 500, cfg.API.GraphQL.MaxSubscriptionConnections)
		require.Equal(t, 20, cfg.API.GraphQL.MaxSubscriptionsPerConnection)
		require.Equal(t, 15, cfg.API.GraphQL.MaxDepth, "the other bounds keep their defaults")
	})
	t.Run("environment", func(t *testing.T) {
		t.Setenv("INDEXER_API_GRAPHQL_MAX_SUBSCRIPTION_CONNECTIONS", "9")
		t.Setenv("INDEXER_API_GRAPHQL_MAX_SUBSCRIPTIONS_PER_CONNECTION", "3")
		cfg, err := LoadUnvalidated("")
		require.NoError(t, err)
		require.Equal(t, 9, cfg.API.GraphQL.MaxSubscriptionConnections)
		require.Equal(t, 3, cfg.API.GraphQL.MaxSubscriptionsPerConnection)
	})
	for name, set := range map[string]func(*APIGraphQLConfig){
		"max_subscription_connections":     func(g *APIGraphQLConfig) { g.MaxSubscriptionConnections = -1 },
		"max_subscriptions_per_connection": func(g *APIGraphQLConfig) { g.MaxSubscriptionsPerConnection = -1 },
	} {
		t.Run(fmt.Sprintf("negative %s", name), func(t *testing.T) {
			cfg := NewConfig()
			set(&cfg.API.GraphQL)
			err := cfg.API.validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), name)
		})
	}
}
