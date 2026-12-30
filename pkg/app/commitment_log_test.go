package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// The block source writes its commitment warnings to the app's logger.
func TestCommitmentWarningsReachTheAppLogger(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	proxy := testchain.NewTamper(srv.URL())
	defer proxy.Close()
	// Report the first transaction of block 1 as one of an unknown type.
	proxy.SetAlter(func(method string, _ []json.RawMessage, result json.RawMessage) json.RawMessage {
		var block map[string]any
		if method != "eth_getBlockByNumber" || json.Unmarshal(result, &block) != nil || block["number"] != "0x1" {
			return result
		}
		block["transactions"].([]any)[0].(map[string]any)["type"] = "0x77"
		out, err := json.Marshal(block)
		require.NoError(t, err)
		return out
	})

	cfg := config.NewConfig()
	cfg.RPC.Endpoint = proxy.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
	cfg.API.Enabled = false
	enableTestChainFeatures(cfg)
	core, logs := observer.New(zap.WarnLevel)
	app, err := NewApp(cfg, zap.New(core), false, "")
	require.NoError(t, err)
	defer app.Shutdown()

	require.NoError(t, app.fetcher.FetchRange(context.Background(), 0, 1))
	require.Equal(t, 1, logs.FilterMessageSnippet("Unknown transaction type").Len())
}

// The declared mode says at startup that it verifies no commitment.
func TestDeclaredModeLogsThatCommitmentsAreNotVerified(t *testing.T) {
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
	cfg.API.Enabled = false
	enableTestChainFeatures(cfg)
	on := true
	declaredMode(cfg)
	cfg.Features[records.Name] = config.FeatureConfig{Enabled: &on}
	require.NoError(t, cfg.SetFeatureSettings(records.Name, receiptsSpec(sc)))

	core, logs := observer.New(zap.InfoLevel)
	app, err := NewApp(cfg, zap.New(core), false, "")
	require.NoError(t, err)
	defer app.Shutdown()
	require.Equal(t, 1, logs.FilterMessageSnippet("bloom and gas used are not verified").Len())
}
