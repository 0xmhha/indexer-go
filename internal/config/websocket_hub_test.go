package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRemovedWebSocketHubSettings: api.enable_websocket named the removed /ws
// event hub. A file that still has the key is refused like any unknown key,
// and the variable is ignored whatever it holds and reported by name.
func TestRemovedWebSocketHubSettings(t *testing.T) {
	base := "rpc:\n  endpoint: \"http://127.0.0.1:8545\"\ndatabase:\n  path: ./data\n"

	for _, value := range []string{"true", "false"} {
		t.Run("file "+value, func(t *testing.T) {
			_, err := Load(writeConfig(t, base+"api:\n  enable_websocket: "+value+"\n"))
			require.ErrorContains(t, err, "line 6: api: unknown setting")
		})
	}

	for _, value := range []string{"true", "false", "maybe"} {
		t.Run("environment "+value, func(t *testing.T) {
			t.Setenv("INDEXER_API_WEBSOCKET", value)
			cfg, err := Load(writeConfig(t, base))
			require.NoError(t, err)
			require.Equal(t, []string{"INDEXER_API_WEBSOCKET is ignored: the /ws event hub was removed; " +
				"subscribe with GraphQL at /graphql/ws"}, cfg.UnsupportedSettings())
		})
	}

	t.Run("keepalive belongs to GraphQL", func(t *testing.T) {
		t.Setenv("INDEXER_API_WEBSOCKET_KEEPALIVE", "true")
		cfg, err := Load(writeConfig(t, base+"api:\n  enable_websocket_keepalive: true\n"))
		require.NoError(t, err)
		require.Empty(t, cfg.UnsupportedSettings())
	})
}
