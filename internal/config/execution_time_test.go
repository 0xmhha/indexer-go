package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGraphQLMaxExecutionTime(t *testing.T) {
	require.Equal(t, 12*time.Second, NewConfig().API.GraphQL.MaxExecutionTime)

	for text, want := range map[string]time.Duration{"3s": 3 * time.Second, "0s": 0} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(path, []byte("api:\n  graphql:\n    max_execution_time: "+text+"\n"), 0o600))
		cfg, err := LoadUnvalidated(path)
		require.NoError(t, err, text)
		assert.Equal(t, want, cfg.API.GraphQL.MaxExecutionTime, text)
	}

	api := NewConfig().API
	api.GraphQL.MaxExecutionTime = -time.Second
	assert.ErrorContains(t, api.validate(), "api.graphql.max_execution_time cannot be negative")
}

func TestJSONRPCMaxExecutionTime(t *testing.T) {
	require.Equal(t, 12*time.Second, NewConfig().API.JSONRPC.MaxExecutionTime)

	for text, want := range map[string]time.Duration{"3s": 3 * time.Second, "0s": 0} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(path, []byte("api:\n  jsonrpc:\n    max_execution_time: "+text+"\n"), 0o600))
		cfg, err := LoadUnvalidated(path)
		require.NoError(t, err, text)
		assert.Equal(t, want, cfg.API.JSONRPC.MaxExecutionTime, text)
		assert.Positive(t, cfg.API.JSONRPC.MaxFiltersPerClient, "the other default of the section")
	}

	t.Setenv("INDEXER_API_JSONRPC_MAX_EXECUTION_TIME", "7s")
	cfg := NewConfig()
	require.NoError(t, cfg.LoadFromEnv())
	assert.Equal(t, 7*time.Second, cfg.API.JSONRPC.MaxExecutionTime)

	api := NewConfig().API
	api.JSONRPC.MaxExecutionTime = -time.Second
	assert.ErrorContains(t, api.validate(), "api.jsonrpc.max_execution_time cannot be negative")
}
