package jsonrpc

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// ethServers returns the handlers of both paths over one store.
func ethServers(t *testing.T, store port.QueryStore, opts Options) map[Protocol]http.Handler {
	t.Helper()
	s := NewServerWithOptions(store, zap.NewNop(), opts)
	t.Cleanup(s.Close)
	return map[Protocol]http.Handler{ProtocolV1: s, ProtocolV2: s.V2()}
}

func resultAnswer(result string) string { return `{"jsonrpc":"2.0","id":1,"result":` + result + `}` }

func TestEthMethodAnswers(t *testing.T) {
	st, b, _ := stableNetStore(t)
	chainID := uint64(8283)
	servers := ethServers(t, st, Options{ChainID: &chainID, ClientVersion: "v1.2.3"})
	ctx := context.Background()

	stored, err := st.GetBlock(ctx, stableNetHeight)
	require.NoError(t, err)
	receipts, err := st.GetReceipts(ctx, []common.Hash{b.Transactions[0].Hash, b.Transactions[1].Hash})
	require.NoError(t, err)
	block := func(full bool) string {
		raw, err := jsonv2.Block(stored, jsonv2.BlockOptions{FullTransactions: full, Receipts: receipts})
		require.NoError(t, err)
		return string(raw)
	}
	// The second transaction is the fee delegation one (0x16).
	tx := stored.Transactions[1]
	require.EqualValues(t, 0x16, tx.Type)
	txJSON, err := jsonv2.Transaction(tx, &jsonv2.Location{BlockHash: b.Hash, BlockNumber: b.Number, Index: 1}, receipts[1])
	require.NoError(t, err)
	require.Contains(t, string(txJSON), `"feePayer"`)
	receiptJSON, err := jsonv2.Receipt(receipts[1], tx)
	require.NoError(t, err)
	hash, txHash := `"`+b.Hash.Hex()+`"`, `"`+tx.Hash.Hex()+`"`
	unknown := `"` + common.Hash{9}.Hex() + `"`

	for _, tc := range []struct{ method, params, want string }{
		{"eth_chainId", "", `"0x205b"`},
		{"eth_chainId", "[]", `"0x205b"`},
		{"net_version", "null", `"8283"`},
		{"web3_clientVersion", "[]", `"indexer-go/v1.2.3"`},
		{"eth_blockNumber", "[]", `"0x21"`},
		{"eth_getBlockByNumber", `["0x21"]`, block(false)},
		{"eth_getBlockByNumber", `["latest",false]`, block(false)},
		{"eth_getBlockByNumber", `["latest",null]`, block(false)},
		{"eth_getBlockByNumber", `["0x21",true]`, block(true)},
		{"eth_getBlockByNumber", `["earliest"]`, "null"},
		{"eth_getBlockByNumber", `["0x22",true]`, "null"},
		{"eth_getBlockByHash", "[" + hash + "]", block(false)},
		{"eth_getBlockByHash", "[" + hash + ",true]", block(true)},
		{"eth_getBlockByHash", "[" + unknown + ",true]", "null"},
		{"eth_getTransactionByHash", "[" + txHash + "]", string(txJSON)},
		{"eth_getTransactionByHash", "[" + unknown + "]", "null"},
		{"eth_getTransactionReceipt", "[" + txHash + "]", string(receiptJSON)},
		{"eth_getTransactionReceipt", "[" + unknown + "]", "null"},
	} {
		for protocol, server := range servers {
			w := serve(server, ctx, rpcCall(tc.method, tc.params))
			assert.JSONEq(t, resultAnswer(tc.want), w.Body.String(), "%s %s %s", protocol, tc.method, tc.params)
		}
	}
}

func TestEthMethodsOnAnEmptyStore(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	for protocol, server := range ethServers(t, st, Options{}) {
		for _, tc := range []struct{ method, params, want string }{
			{"eth_blockNumber", "", `"0x0"`},
			{"eth_getBlockByNumber", `["latest",true]`, "null"},
			{"eth_getBlockByNumber", `["earliest"]`, "null"},
			{"web3_clientVersion", "", `"indexer-go/dev"`},
		} {
			w := serve(server, context.Background(), rpcCall(tc.method, tc.params))
			assert.JSONEq(t, resultAnswer(tc.want), w.Body.String(), "%s %s", protocol, tc.method)
		}
		// Without a chain id neither method answers 0.
		for _, method := range []string{"eth_chainId", "net_version"} {
			w := serve(server, context.Background(), rpcCall(method, ""))
			assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"chain id is not known"}}`,
				w.Body.String(), "%s %s", protocol, method)
		}
	}
}

func TestEthMethodsRefuseParams(t *testing.T) {
	st, _, _ := stableNetStore(t)
	hash := `"` + common.Hash{9}.Hex() + `"`
	for _, tc := range []struct{ method, params, reason string }{
		{"eth_chainId", `[1]`, "the method takes no params"},
		{"eth_blockNumber", `["latest"]`, "the method takes no params"},
		{"net_version", `{"a":1}`, "the method takes no params"},
		{"web3_clientVersion", `[null]`, "the method takes no params"},
		{"rpc_modules", `[{}]`, "the method takes no params"},
		{"eth_getBlockByNumber", ``, "missing block"},
		{"eth_getBlockByNumber", `{"block":"latest"}`, "params must be an array"},
		{"eth_getBlockByNumber", `[null,true]`, "missing block"},
		{"eth_getBlockByNumber", `[33]`, "block must be a string"},
		{"eth_getBlockByNumber", `["33"]`, `block must be a hex quantity such as "0x1a", without leading zeros`},
		{"eth_getBlockByNumber", `["pending"]`, `block "pending" is not supported: use "latest", "earliest" or a number`},
		{"eth_getBlockByNumber", `["latest",1]`, "full must be a boolean"},
		{"eth_getBlockByNumber", `["latest",true,1]`, "too many params: at most 2"},
		{"eth_getBlockByHash", `["0x12"]`, "hash must be 32 bytes in hex with 0x"},
		{"eth_getBlockByHash", `[` + hash + `,"true"]`, "full must be a boolean"},
		{"eth_getTransactionByHash", `[]`, "missing hash"},
		{"eth_getTransactionByHash", `[` + hash + `,true]`, "too many params: at most 1"},
		{"eth_getTransactionReceipt", `[1]`, "hash must be a string"},
	} {
		for protocol, server := range ethServers(t, st, Options{}) {
			w := serve(server, context.Background(), rpcCall(tc.method, tc.params))
			var answer struct {
				Error *Error `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer), w.Body.String())
			require.NotNil(t, answer.Error, "%s %s %s", protocol, tc.method, tc.params)
			assert.Equal(t, InvalidParams, answer.Error.Code, "%s %s %s", protocol, tc.method, tc.params)
			assert.Equal(t, tc.reason, answer.Error.Data, "%s %s %s", protocol, tc.method, tc.params)
		}
	}
}

func TestEthMethodsKeepStoreCauses(t *testing.T) {
	st, b, _ := stableNetStore(t)
	broken := &faultyStore{QueryStore: st, blockErr: storeFailure(), txErr: storeFailure(), heightErr: storeFailure()}
	hash := `["` + b.Transactions[0].Hash.Hex() + `"]`
	for protocol, server := range ethServers(t, broken, Options{}) {
		for _, tc := range []struct{ method, params, message string }{
			{"eth_blockNumber", "", "failed to get latest height"},
			{"eth_getBlockByNumber", `["latest"]`, "failed to get block"},
			{"eth_getBlockByHash", hash, "failed to get block"},
			{"eth_getTransactionByHash", hash, "failed to get transaction"},
			{"eth_getTransactionReceipt", hash, "failed to get transaction"},
		} {
			w := serve(server, context.Background(), rpcCall(tc.method, tc.params))
			assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":`+strconv.Quote(tc.message)+`,"data":"internal error"}}`,
				w.Body.String(), "%s %s", protocol, tc.method)
		}
	}
}

func TestRPCModules(t *testing.T) {
	restoreRegistry(t)
	for _, name := range []string{"idx_probe", "wbft_probe", "unprefixed"} {
		RegisterSpec(Spec{Name: name, Handler: nothing, Protocols: Protocols()})
	}
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	servers := ethServers(t, st, Options{})
	standard := `"eth":"1.0","net":"1.0","rpc":"1.0","web3":"1.0"`

	w := serve(servers[ProtocolV1], context.Background(), rpcCall("rpc_modules", ""))
	assert.JSONEq(t, resultAnswer(`{`+standard+`}`), w.Body.String())

	w = serve(servers[ProtocolV2], context.Background(), rpcCall("rpc_modules", "[]"))
	var answer struct {
		Result map[string]string `json:"result"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
	for module, version := range map[string]string{
		"eth": "1.0", "net": "1.0", "rpc": "1.0", "web3": "1.0", "idx": "2.0", "wbft": "2.0",
	} {
		assert.Equal(t, version, answer.Result[module], module)
	}
	assert.NotContains(t, answer.Result, "unprefixed")
	assert.NotContains(t, answer.Result, "notification")
}

func TestOpenRPCSaysWhatTheStandardMethodsAre(t *testing.T) {
	st, _, _ := stableNetStore(t)
	for protocol, server := range ethServers(t, st, Options{}) {
		w := serve(server, context.Background(), rpcCall(discoverMethod, ""))
		var answer struct {
			Result struct {
				Info struct{ Description string }
			}
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
		assert.Contains(t, answer.Result.Info.Description, "read-only part of the Ethereum API", protocol)
		assert.Contains(t, answer.Result.Info.Description, "no eth_call", protocol)
	}
}
