package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestEthMethodsMatchTheNode indexes the default test chain and asks the
// indexer, on both JSON-RPC paths, what a client asks a node: every field the
// indexer answers must be what the node answers for it, and go-ethereum's
// client must read the answers.
func TestEthMethodsMatchTheNode(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	cfg.API.RateLimit.Enabled = false
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	head := sc.Chain.Head()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, head))

	base := fmt.Sprintf("http://127.0.0.1:%d", cfg.API.Port)
	require.Eventually(t, func() bool {
		resp, err := http.Get(base + "/health")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)

	node, err := rpc.DialContext(ctx, srv.URL())
	require.NoError(t, err)
	t.Cleanup(node.Close)
	nodeClient := ethclient.NewClient(node)

	for _, path := range []string{"/rpc", "/rpc/v2"} {
		t.Run(path, func(t *testing.T) {
			indexer, err := rpc.DialContext(ctx, base+path)
			require.NoError(t, err)
			t.Cleanup(indexer.Close)
			client := ethclient.NewClient(indexer)

			number, err := client.BlockNumber(ctx)
			require.NoError(t, err)
			assert.Equal(t, head, number)
			wantID, err := nodeClient.ChainID(ctx)
			require.NoError(t, err)
			gotID, err := client.ChainID(ctx)
			require.NoError(t, err)
			assert.Equal(t, wantID, gotID)

			both := func(method string, params ...any) (got, want any) {
				require.NoError(t, indexer.CallContext(ctx, &got, method, params...), method)
				require.NoError(t, node.CallContext(ctx, &want, method, params...), method)
				return got, want
			}
			transactions := 0
			for n := range head + 1 {
				got, want := both("eth_getBlockByNumber", hexutil.Uint64(n), true)
				for _, tx := range want.(map[string]any)["transactions"].([]any) {
					withPricePaid(t, ctx, node, tx.(map[string]any))
				}
				assertSameAsNode(t, fmt.Sprintf("block %d", n), got, want)

				block, err := client.BlockByNumber(ctx, new(big.Int).SetUint64(n))
				require.NoError(t, err, "block %d", n)
				assert.Equal(t, want.(map[string]any)["hash"], block.Hash().Hex(), "block %d", n)

				for _, tx := range block.Transactions() {
					transactions++
					got, want := both("eth_getTransactionByHash", tx.Hash())
					withPricePaid(t, ctx, node, want.(map[string]any))
					assertSameAsNode(t, "transaction "+tx.Hash().Hex(), got, want)
					got, want = both("eth_getTransactionReceipt", tx.Hash())
					assertSameAsNode(t, "receipt "+tx.Hash().Hex(), got, want)

					read, pending, err := client.TransactionByHash(ctx, tx.Hash())
					require.NoError(t, err)
					assert.False(t, pending)
					assert.Equal(t, tx.Hash(), read.Hash())
					receipt, err := client.TransactionReceipt(ctx, tx.Hash())
					require.NoError(t, err)
					assert.Equal(t, tx.Hash(), receipt.TxHash)
					assert.Equal(t, n, receipt.BlockNumber.Uint64())
				}
			}
			assert.Positive(t, transactions)
			_, _, err = client.TransactionByHash(ctx, common.Hash{1})
			assert.ErrorContains(t, err, "not found")
		})
	}
}

// withPricePaid gives a transaction of the node the price paid as gasPrice,
// as a node of a real chain answers for a mined transaction and the test
// chain leaves out.
func withPricePaid(t *testing.T, ctx context.Context, node *rpc.Client, tx map[string]any) {
	t.Helper()
	if tx["gasPrice"] != nil {
		return
	}
	var receipt map[string]any
	require.NoError(t, node.CallContext(ctx, &receipt, "eth_getTransactionReceipt", tx["hash"]))
	tx["gasPrice"] = receipt["effectiveGasPrice"]
}

// assertSameAsNode compares what the indexer answers with what the node does,
// field by field. Hex is compared without case.
func assertSameAsNode(t *testing.T, at string, got, want any) {
	t.Helper()
	switch g := got.(type) {
	case map[string]any:
		w, ok := want.(map[string]any)
		if !assert.True(t, ok, "%s: node has no object", at) {
			return
		}
		keys := make([]string, 0, len(g))
		for k := range g {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if _, ok := w[k]; ok {
				assertSameAsNode(t, at+"."+k, g[k], w[k])
			}
		}
		// The test chain writes null for what a value does not have, an empty
		// root and a zero blockTimestamp.
		for k := range w {
			if _, ok := g[k]; !ok && w[k] != nil {
				assert.Contains(t, []string{"root", "blockTimestamp"}, k, "%s: the indexer leaves %q out", at, k)
			}
		}
		// Its receipts do not say the type.
		for k := range g {
			if _, ok := w[k]; !ok {
				assert.Equal(t, "type", k, "%s: the node does not say %q", at, k)
			}
		}
	case []any:
		w, ok := want.([]any)
		if !assert.True(t, ok, "%s: node has no list", at) || !assert.Len(t, g, len(w), at) {
			return
		}
		for i := range g {
			assertSameAsNode(t, fmt.Sprintf("%s[%d]", at, i), g[i], w[i])
		}
	case string:
		w, ok := want.(string)
		assert.True(t, ok && strings.EqualFold(g, w), "%s: indexer %v, node %v", at, g, want)
	default:
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		assert.JSONEq(t, string(b), string(a), at)
	}
}

// TestEthChainIDOfMultiChain: each chain answers its own chain id.
func TestEthChainIDOfMultiChain(t *testing.T) {
	evm, snet := testchain.BuildDefault(), testchain.BuildStableNet()
	evmSrv, snetSrv := testchain.NewServer(evm.Chain), testchain.NewServer(snet.Chain)
	t.Cleanup(evmSrv.Close)
	t.Cleanup(snetSrv.Close)
	cfg := multiChainConfig(t, filepath.Join(t.TempDir(), "db"),
		chainEntry("evm", evmSrv.URL()), chainEntry("stablenet", snetSrv.URL()))
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	defer func() { stop(); <-done; app.Shutdown() }()

	base := fmt.Sprintf("http://127.0.0.1:%d", cfg.API.Port)
	for id, srv := range map[string]*testchain.Server{"evm": evmSrv, "stablenet": snetSrv} {
		node, err := ethclient.DialContext(ctx, srv.URL())
		require.NoError(t, err)
		t.Cleanup(node.Close)
		want, err := node.ChainID(ctx)
		require.NoError(t, err)
		for _, path := range []string{"/rpc", "/rpc/v2"} {
			client, err := ethclient.DialContext(ctx, base+"/chains/"+id+path)
			require.NoError(t, err)
			t.Cleanup(client.Close)
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				got, err := client.ChainID(ctx)
				if assert.NoError(c, err) {
					assert.Equal(c, want, got)
				}
			}, time.Minute, 50*time.Millisecond, "%s %s", id, path)
		}
	}
}
