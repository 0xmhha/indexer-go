package config

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMissingSettingErrorCarriesKeys: a required setting without a value
// is reported by its YAML key alone; the message is unchanged.
func TestMissingSettingErrorCarriesKeys(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
		key    string
		msg    string
	}{
		{"rpc endpoint", func(c *Config) { c.RPC.Endpoint = "" }, KeyRPCEndpoint, "RPC endpoint is required"},
		{"database path", func(c *Config) { c.Database.Path = "" }, KeyDatabasePath, "database path is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewConfig()
			c.RPC.Endpoint = "http://127.0.0.1:1"
			c.Database.Path = "/fake/indexer-db"
			tc.mutate(c)
			err := c.Validate()
			var missing *MissingSettingError
			require.True(t, errors.As(err, &missing), "%v", err)
			require.Equal(t, []string{tc.key}, missing.Keys)
			require.EqualError(t, err, tc.msg)
		})
	}
	require.EqualError(t, &MissingSettingError{Keys: []string{KeyRPCEndpoint, "other.key"}}, "RPC endpoint is required; other.key is required")
}
