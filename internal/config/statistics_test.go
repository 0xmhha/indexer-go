package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestMaxConcurrentStatistics(t *testing.T) {
	cfg := NewConfig()
	assert.Equal(t, 2, cfg.API.MaxConcurrentStatistics)

	require.NoError(t, yaml.Unmarshal([]byte("api:\n  max_concurrent_statistics: 0\n"), cfg))
	assert.Zero(t, cfg.API.MaxConcurrentStatistics, "0 turns the limit off")

	t.Setenv("INDEXER_API_MAX_CONCURRENT_STATISTICS", "5")
	require.NoError(t, cfg.LoadFromEnv())
	assert.Equal(t, 5, cfg.API.MaxConcurrentStatistics)

	cfg.API.MaxConcurrentStatistics = -1
	require.ErrorContains(t, cfg.API.validate(), "max_concurrent_statistics")

	t.Setenv("INDEXER_API_MAX_CONCURRENT_STATISTICS", "two")
	require.ErrorContains(t, cfg.LoadFromEnv(), "INDEXER_API_MAX_CONCURRENT_STATISTICS")
}
