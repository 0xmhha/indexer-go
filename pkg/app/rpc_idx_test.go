package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// rpcCaller answers one JSON-RPC call posted to path, with its result.
type rpcCaller func(path, method string, params any) json.RawMessage

func routerCaller(t *testing.T, router http.Handler) rpcCaller {
	return func(path, method string, params any) json.RawMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		require.NoError(t, err)
		var answer struct {
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		out := serve(t, router, http.MethodPost, path, string(body))
		require.NoError(t, json.Unmarshal([]byte(out), &answer))
		require.Empty(t, string(answer.Error), "%s %s %s", path, method, body)
		return answer.Result
	}
}

// rpcObject holds the members of a block, a transaction or a receipt that
// identify it. transactions are hashes in a block without transaction objects.
type rpcObject struct {
	Number           string          `json:"number"`
	Hash             string          `json:"hash"`
	Transactions     json.RawMessage `json:"transactions"`
	BlockNumber      string          `json:"blockNumber"`
	BlockHash        string          `json:"blockHash"`
	TransactionIndex string          `json:"transactionIndex"`
	TransactionHash  string          `json:"transactionHash"`
	From             string          `json:"from"`
	To               string          `json:"to"`
}

// identity is the object in one letter case: version 1 writes addresses with
// capitals.
func identity(t *testing.T, raw json.RawMessage) rpcObject {
	t.Helper()
	var o rpcObject
	require.NoError(t, json.Unmarshal(raw, &o), string(raw))
	if o.From != "" {
		o.From = common.HexToAddress(o.From).Hex()
	}
	if o.To != "" {
		o.To = common.HexToAddress(o.To).Hex()
	}
	return o
}

// TestRPCIdxMatchesVersion1 indexes the test chain in multichain mode and
// reads every idx_* method over /chains/<id>/rpc/v2: the ids, order and
// numbers are those of the version 1 methods they replace.
func TestRPCIdxMatchesVersion1(t *testing.T) {
	scenarios := map[string]*testchain.Scenario{
		"evm":       testchain.BuildDefault(),
		"stablenet": &testchain.BuildStableNet().Scenario,
	}
	var chains []string
	endpoints := map[string]string{}
	for _, id := range []string{"evm", "stablenet"} {
		srv := testchain.NewServer(scenarios[id].Chain)
		t.Cleanup(srv.Close)
		chains, endpoints[id] = append(chains, id), srv.URL()
	}
	cfg := multiChainConfig(t, filepath.Join(t.TempDir(), "db"),
		chainEntry(chains[0], endpoints[chains[0]]), chainEntry(chains[1], endpoints[chains[1]]))
	// The comparison makes more calls than one client may in a second.
	cfg.API.RateLimit.PerSecond, cfg.API.RateLimit.Burst = 1e6, 1e6
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- app.Run(runCtx) }()
	defer func() {
		stop()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("run: %v", err)
		}
		app.Shutdown()
	}()
	for _, id := range chains {
		require.Eventually(t, func() bool {
			ci, err := app.multichain.manager.GetChain(id)
			if err != nil {
				return false
			}
			h, ok := ci.IndexedHeight(ctx)
			return ok && h == scenarios[id].Chain.Head()
		}, time.Minute, 20*time.Millisecond, "chain %s indexed to its head", id)
	}
	call := routerCaller(t, app.apiServer.Router())
	for _, id := range chains {
		t.Run(id, func(t *testing.T) {
			compareIdxWithVersion1(t, call, "/chains/"+id+"/rpc", scenarios[id].Chain.Head())
		})
	}
}

func compareIdxWithVersion1(t *testing.T, call rpcCaller, path string, head uint64) {
	v1 := func(method string, params any) json.RawMessage { return call(path, method, params) }
	v2 := func(method string, params any) json.RawMessage { return call(path+"/v2", method, params) }
	quantity := func(n uint64) string { return fmt.Sprintf("0x%x", n) }

	var height string
	require.NoError(t, json.Unmarshal(v2("idx_getLatestHeight", nil), &height))
	require.Equal(t, quantity(head), height)

	addresses := map[string]bool{}
	for n := uint64(0); n <= head; n++ {
		want := identity(t, v1("getBlock", map[string]any{"number": n}))
		byNumber := v2("idx_getBlock", map[string]any{"number": quantity(n)})
		require.Equal(t, want, identity(t, byNumber), "block %d", n)
		require.Equal(t, identity(t, v1("getBlockByHash", map[string]any{"hash": want.Hash})),
			identity(t, v2("idx_getBlock", map[string]any{"hash": want.Hash})), "block %d by hash", n)

		var block struct {
			Timestamp    string   `json:"timestamp"`
			Transactions []string `json:"transactions"`
		}
		require.NoError(t, json.Unmarshal(byNumber, &block))
		at, err := strconv.ParseUint(block.Timestamp, 0, 64)
		require.NoError(t, err)
		require.Equal(t, identity(t, v1("getBlockByTimestamp", map[string]any{"timestamp": at})),
			identity(t, v2("idx_getBlock", map[string]any{"timestamp": block.Timestamp})), "block %d by time", n)

		for _, hash := range block.Transactions {
			params := map[string]any{"hash": hash}
			tx := identity(t, v2("idx_getTransaction", params))
			require.Equal(t, identity(t, v1("getTxResult", params)), tx, "transaction %s", hash)
			// The version 1 receipt has no sender and no recipient.
			receipt := identity(t, v2("idx_getReceipt", params))
			receipt.From, receipt.To = "", ""
			require.Equal(t, identity(t, v1("getTxReceipt", params)), receipt, "receipt %s", hash)
			addresses[tx.From] = true
			if tx.To != "" {
				addresses[tx.To] = true
			}
		}
	}
	require.NotEmpty(t, addresses)

	for address := range addresses {
		var filtered struct {
			Nodes      []json.RawMessage `json:"nodes"`
			NextCursor *string           `json:"nextCursor"`
		}
		require.NoError(t, json.Unmarshal(v1("getTransactionsByAddressFiltered", map[string]any{
			"address": address, "limit": 100, "filter": map[string]any{"fromBlock": 0, "toBlock": head},
		}), &filtered))
		require.Nil(t, filtered.NextCursor, "one page holds the test chain")
		want := make([]rpcObject, len(filtered.Nodes))
		for i, node := range filtered.Nodes {
			want[i] = identity(t, node)
		}
		slices.Reverse(want) // version 1 lists the oldest first

		var got []rpcObject
		params := map[string]any{"address": address, "limit": 2}
		for {
			var page struct {
				Transactions []json.RawMessage `json:"transactions"`
				NextCursor   *string           `json:"nextCursor"`
			}
			require.NoError(t, json.Unmarshal(v2("idx_listTransactions", params), &page))
			for _, raw := range page.Transactions {
				got = append(got, identity(t, raw))
			}
			if page.NextCursor == nil {
				break
			}
			params["after"] = *page.NextCursor
		}
		require.Equal(t, want, got, "transactions of %s", address)
	}
}
