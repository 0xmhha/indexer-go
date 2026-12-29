package app

import (
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// newAuthTestApp serves the API of a test chain with the given
// configuration changes and returns its base URL. The application is not
// run; the API server starts with NewApp.
func newAuthTestApp(t *testing.T, mutate func(cfg *config.Config)) string {
	t.Helper()
	var app *App
	return newAuthTestAppWith(t, mutate, &app)
}

// newAuthTestAppWith is newAuthTestApp that also gives the App.
func newAuthTestAppWith(t *testing.T, mutate func(cfg *config.Config), built **App) string {
	t.Helper()
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
	cfg.API.Enabled = true
	cfg.API.Host = "127.0.0.1"
	cfg.API.Port = freeAPIPort(t)
	cfg.API.EnableGraphQL = true
	cfg.API.EnableJSONRPC = true
	cfg.API.EnableWebSocket = false
	cfg.Notifications.Enabled = true
	enableTestChainFeatures(cfg)
	mutate(cfg)
	cfg.SetDefaults()
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	*built = app
	base := fmt.Sprintf("http://127.0.0.1:%d", cfg.API.Port)
	require.Eventually(t, func() bool {
		resp, err := http.Get(base + "/health")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)
	return base
}

func TestAPIKeyAuthIsWiredFromConfig(t *testing.T) {
	const key = "wiring-key-0123456789abcdef"
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.Keys = map[string]string{"web": key}
		cfg.API.EnableKeyAuth = true
	})

	get := func(path, apiKey string) int {
		req, _ := http.NewRequest(http.MethodGet, base+path, nil)
		if apiKey != "" {
			req.Header.Set("X-API-Key", apiKey)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	assert.Equal(t, http.StatusUnauthorized, get("/graphql?query=%7BlatestHeight%7D", ""), "no key")
	assert.Equal(t, http.StatusUnauthorized, get("/graphql?query=%7BlatestHeight%7D", "wrong-key"), "unknown key")
	assert.NotEqual(t, http.StatusUnauthorized, get("/graphql?query=%7BlatestHeight%7D", key), "valid key")
	assert.Equal(t, http.StatusOK, get("/health", ""), "health stays open")
}
