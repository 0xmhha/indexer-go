package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestAPIExecutionTimeLimitIsWiredFromConfig: the execution time limit of the
// configuration reaches the GraphQL handler of an App. The limit of 1ns ends
// every query before it starts.
func TestAPIExecutionTimeLimitIsWiredFromConfig(t *testing.T) {
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.GraphQL.MaxExecutionTime = time.Nanosecond
	})
	res, err := http.Post(base+"/graphql", "application/json", strings.NewReader(`{"query":"{ latestHeight }"}`))
	require.NoError(t, err)
	defer func() { require.NoError(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), `"code":"QUERY_TIMEOUT"`)
}

// The JSON-RPC limit reaches every JSON-RPC path of an App. A limit of 1ns is
// over before the first call.
func TestJSONRPCExecutionTimeLimitIsWiredFromConfig(t *testing.T) {
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.JSONRPC.MaxExecutionTime = time.Nanosecond
	})
	for _, path := range []string{"/rpc", "/rpc/v1", "/rpc/v2"} {
		res, err := http.Post(base+path, "application/json",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"eth_blockNumber","params":[]}`))
		require.NoError(t, err)
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Contains(t, string(body), `"code":-32061`, path)
	}
}

// The same limit reaches the JSON-RPC paths of each chain of a multi-chain App.
func TestJSONRPCExecutionTimeLimitIsWiredToEveryChain(t *testing.T) {
	srv := testchain.NewServer(testchain.BuildDefault().Chain)
	t.Cleanup(srv.Close)
	cfg := multiChainConfig(t, filepath.Join(t.TempDir(), "db"), chainEntry("a", srv.URL()))
	cfg.API.JSONRPC.MaxExecutionTime = time.Nanosecond
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	defer func() { stop(); <-done; app.Shutdown() }()

	base := fmt.Sprintf("http://127.0.0.1:%d/chains/a", cfg.API.Port)
	for _, path := range []string{"/rpc", "/rpc/v1", "/rpc/v2"} {
		// Until the server listens and the chain runs, requests fail or answer 503.
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			res, err := http.Post(base+path, "application/json",
				strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"eth_blockNumber","params":[]}`))
			if !assert.NoError(c, err) {
				return
			}
			defer func() { assert.NoError(c, res.Body.Close()) }()
			body, err := io.ReadAll(res.Body)
			assert.NoError(c, err)
			assert.Contains(c, string(body), `"code":-32061`)
		}, 20*time.Second, 50*time.Millisecond, path)
	}
}
