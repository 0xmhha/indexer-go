package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestConfigSubscriptionCatchUp: the catch-up read bound defaults to 2, the
// per-client connection limit and the init timeout are off; the file and the
// environment set them and they cannot be negative.
func TestConfigSubscriptionCatchUp(t *testing.T) {
	a := NewConfig().API
	require.Equal(t, 2, a.SubscriptionMaxCatchUpReads)
	require.Zero(t, a.MaxSubscriptionConnectionsPerClient)
	require.Zero(t, a.SubscriptionInitTimeout)

	path := filepath.Join(t.TempDir(), "c.yaml")
	yml := "api:\n  subscription_max_catch_up_reads: 1\n  max_subscription_connections_per_client: 8\n  subscription_init_timeout: 3s\n"
	require.NoError(t, os.WriteFile(path, []byte(yml), 0o600))
	cfg, err := LoadUnvalidated(path)
	require.NoError(t, err)
	require.Equal(t, 1, cfg.API.SubscriptionMaxCatchUpReads)
	require.Equal(t, 8, cfg.API.MaxSubscriptionConnectionsPerClient)
	require.Equal(t, 3*time.Second, cfg.API.SubscriptionInitTimeout)

	for name, set := range map[string]func(*APIConfig){
		"subscription_max_catch_up_reads":         func(a *APIConfig) { a.SubscriptionMaxCatchUpReads = -1 },
		"max_subscription_connections_per_client": func(a *APIConfig) { a.MaxSubscriptionConnectionsPerClient = -1 },
		"subscription_init_timeout":               func(a *APIConfig) { a.SubscriptionInitTimeout = -time.Second },
	} {
		cfg := NewConfig()
		set(&cfg.API)
		require.ErrorContains(t, cfg.API.validate(), name)
	}
}
