package api

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feed"
)

var updateChains = flag.Bool("update", false, "rewrite testdata/chains-response.json")

// listedChains are chains the API lists and does not serve.
type listedChains []*multichain.ChainInfo

func (listedChains) ChainStore(string) (port.QueryStore, *events.EventBus, bool) {
	return nil, nil, false
}

func (c listedChains) ListChains() []*multichain.ChainInfo { return c }

// TestChainsResponseJSON pins the body of GET /chains for chains whose
// configuration sets every field: the fields the API serves, their names,
// and the node URLs reduced to scheme and host.
func TestChainsResponseJSON(t *testing.T) {
	on, off := true, false
	blocks, bytesMax, batch := 128, int64(1<<20), 8
	full := config.ChainConfig{
		Feed:              &feed.Config{Module: "fake-module", Window: "fake-window"},
		NodeFeedSocket:    "/fake/node-feed.sock",
		CoalesceReads:     &on,
		AcquisitionQueue:  &on,
		QueueBlocks:       &blocks,
		QueueMaxBytes:     &bytesMax,
		StatePrefetch:     &off,
		StateBatchSize:    &batch,
		ID:                "fake-chain",
		Name:              "Fake Chain",
		RPCEndpoint:       "https://user:fake-secret@node.invalid:8545/v3/fake-key?key=fake-key",
		WSEndpoint:        "wss://node.invalid:8546/ws/fake-key",
		FallbackEndpoints: []string{"http://fallback.invalid:8545/fake-key"},
		ChainID:           4242,
		AdapterType:       "evm",
		StartHeight:       7,
		Enabled:           true,
		Workers:           3,
		BatchSize:         9,
		RPCTimeout:        11 * time.Second,
	}
	bare := config.ChainConfig{ID: "bare-chain", Name: "Bare Chain", RPCEndpoint: "not a url", ChainID: 1}

	// Fixed times: the golden must not depend on when the test runs.
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	started := created.Add(time.Minute)
	var infos listedChains
	for i, cfg := range []config.ChainConfig{full, bare} {
		info := multichain.NewChainInstance(&cfg, nil, zap.NewNop()).Info()
		info.CreatedAt = created
		if i == 0 {
			info.StartedAt = &started
		}
		infos = append(infos, info)
	}

	cr := &chainRoutes{chains: infos}
	rec := httptest.NewRecorder()
	cr.list(rec, httptest.NewRequest(http.MethodGet, "/chains", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	var indented bytes.Buffer
	require.NoError(t, json.Indent(&indented, rec.Body.Bytes(), "", "  "))
	got := indented.String()

	golden := filepath.Join("testdata", "chains-response.json")
	if *updateChains {
		require.NoError(t, os.WriteFile(golden, []byte(got), 0o644))
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	require.Equal(t, string(want), got)
	for _, secret := range []string{"fake-secret", "fake-key", "fallback", "node-feed", "fake-module"} {
		require.NotContains(t, got, secret)
	}
}
