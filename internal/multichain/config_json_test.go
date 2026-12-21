package multichain

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/feed"
)

var updateJSON = flag.Bool("update", false, "rewrite testdata/chain-config.json")

// TestChainConfigJSON pins the JSON form of ChainConfig: its field names
// and the fields it hides (the feed, the node feed socket and the fallback
// URLs, which often carry credentials).
func TestChainConfigJSON(t *testing.T) {
	on, off := true, false
	blocks, bytes, batch := 128, int64(1<<20), 8
	cfg := ChainConfig{
		Feed:              &feed.Config{Module: "fake-module", Window: "fake-window"},
		NodeFeedSocket:    "/fake/node-feed.sock",
		CoalesceReads:     &on,
		AcquisitionQueue:  &on,
		QueueBlocks:       &blocks,
		QueueMaxBytes:     &bytes,
		StatePrefetch:     &off,
		StateBatchSize:    &batch,
		ID:                "fake-chain",
		Name:              "Fake Chain",
		RPCEndpoint:       "http://node.invalid:8545/fake-key",
		WSEndpoint:        "ws://node.invalid:8546",
		FallbackEndpoints: []string{"http://fallback.invalid:8545/fake-key"},
		ChainID:           4242,
		AdapterType:       "evm",
		StartHeight:       7,
		Enabled:           true,
		Workers:           3,
		BatchSize:         9,
		RPCTimeout:        11 * time.Second,
	}
	v := reflect.ValueOf(cfg)
	for i := range v.NumField() {
		require.False(t, v.Field(i).IsZero(), "set %s so the golden shows it", v.Type().Field(i).Name)
	}
	got, err := json.MarshalIndent(cfg, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')

	golden := filepath.Join("testdata", "chain-config.json")
	if *updateJSON {
		require.NoError(t, os.WriteFile(golden, got, 0o644))
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got))
}
