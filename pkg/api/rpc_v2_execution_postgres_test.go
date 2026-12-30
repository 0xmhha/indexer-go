package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc/schematest"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type v2Answer struct {
	Result json.RawMessage `json:"result"`
	Error  *jsonrpc.Error  `json:"error"`
}

// v2Server calls a server over a PostgreSQL store on the version 2 path.
type v2Server struct {
	answered func(method, params string) json.RawMessage // checked against the served document
	refused  func(method, params string, code int) *jsonrpc.Error
}

func serveV2Postgres(t *testing.T, ctx context.Context, st *postgres.Store) v2Server {
	t.Helper()
	cfg := DefaultConfig()
	cfg.ReserveQueryReader = true
	cfg.EnableRateLimit = false
	server, err := NewServer(cfg, zap.NewNop(), st)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop(context.Background())) })
	send := func(method, params string) v2Answer {
		t.Helper()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)
		req := httptest.NewRequest("POST", cfg.JSONRPCPath+"/v2", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.Router().ServeHTTP(w, req.WithContext(ctx))
		var out v2Answer
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
		return out
	}
	document, err := schematest.Load(send("rpc.discover", `{}`).Result)
	require.NoError(t, err)
	return v2Server{
		answered: func(method, params string) json.RawMessage {
			t.Helper()
			out := send(method, params)
			require.Nil(t, out.Error, "%s %s", method, params)
			require.Empty(t, document.CheckResult(method, out.Result), "%s %s", method, params)
			return out.Result
		},
		refused: func(method, params string, code int) *jsonrpc.Error {
			t.Helper()
			out := send(method, params)
			require.NotNil(t, out.Error, "%s %s: %s", method, params, out.Result)
			require.Equal(t, code, out.Error.Code, "%s %s: %v", method, params, out.Error)
			return out.Error
		},
	}
}

// TestV2ExecutionMethodsPostgres calls the version 2 methods that answer from
// execution data on a store in execution mode, and checks every answer against
// the served document.
func TestV2ExecutionMethodsPostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	st, _, _ := internalTestStore(t, ctx)
	anchor := execwire.Ref{Generation: 1, Height: 5, Hash: execwire.Hash{1}}
	root, stateRoot := execwire.Hash{9}, execwire.Hash{8}
	require.NoError(t, st.SetBlock(ctx, &model.Block{Number: anchor.Height, Hash: common.Hash(anchor.Hash), StateRoot: common.Hash(root)}))
	require.NoError(t, st.InitExecution(ctx, port.ExecutionConfig{Chain: execwire.Chain{ID: "8283", Genesis: anchor.Hash}, Anchor: anchor, AnchorRoot: root, PartitionBlocks: 100}))

	holder := execwire.Address{0xaa}
	code := []byte{0x60, 0x00}
	codeHash := execwire.Hash(crypto.Keccak256Hash(code))
	account := execwire.Account{Exists: true, Nonce: 3, Balance: execwire.Word{31: 200}, CodeHash: codeHash, StorageRoot: execwire.Hash{5}, Extra: 1}
	require.NoError(t, st.SeedExecution(ctx, port.ExecutionBaseline{Ref: anchor, Root: root,
		Accounts: []execwire.AccountChange{{Address: holder, Before: account, After: account, Baseline: true}},
		Storage:  []execwire.StorageChange{{Address: holder, Slot: execwire.Word{31: 1}, Before: execwire.Word{31: 7}, After: execwire.Word{31: 7}, Baseline: true}},
		Code:     []execwire.Code{{Hash: codeHash, Bytes: code}},
	}))

	mixed, many, plain, legacy := common.Hash{0x11}, common.Hash{0x12}, common.Hash{0x13}, common.Hash{0x21}
	from, to, other := execwire.Address{1}, execwire.Address{2}, execwire.Address{3}
	one := execwire.Word{31: 1}
	frame := func(tx common.Hash, index uint32, parent int32, typ string, target *execwire.Address, value *execwire.Word, failure string) execwire.CallFrame {
		return execwire.CallFrame{TransactionHash: execwire.Hash(tx), TransactionIndex: index, Parent: parent, Type: typ, From: to, To: target, Value: value, Gas: 100, GasUsed: 10, Input: []byte{0xab}, Output: []byte{}, Error: failure}
	}
	rootFrame := func(tx common.Hash, index uint32) execwire.CallFrame {
		return execwire.CallFrame{TransactionHash: execwire.Hash(tx), TransactionIndex: index, Parent: -1, Type: "CALL", From: from, To: &to, Value: &one, Gas: 60000, GasUsed: 21000, Input: []byte{}, Output: []byte{}}
	}
	frames := []execwire.CallFrame{
		rootFrame(mixed, 0),
		frame(mixed, 0, 0, "CALL", &other, &one, ""),
		frame(mixed, 0, 0, "STATICCALL", &other, nil, ""),
		frame(mixed, 0, 0, "CREATE", nil, &one, "out of gas"),
		rootFrame(many, 1),
	}
	const children = 120
	for range children {
		frames = append(frames, frame(many, 1, 4, "CALL", &other, &one, ""))
	}
	frames = append(frames, rootFrame(plain, 2))
	ref1 := execwire.Ref{Generation: 1, Height: 6, Hash: execwire.Hash{2}}
	ref2 := execwire.Ref{Generation: 1, Height: 7, Hash: execwire.Hash{3}}
	publishInternalBlock(t, ctx, st, ref1, anchor.Hash, []common.Hash{mixed, many, plain}, frames)
	publishInternalBlock(t, ctx, st, ref2, ref1.Hash, []common.Hash{legacy}, nil)

	v2 := serveV2Postgres(t, ctx, st)
	answered, refused := v2.answered, v2.refused
	// pages follows a list to the end.
	pages := func(method, member, params string, limit int) []map[string]any {
		t.Helper()
		var all []map[string]any
		after := "null"
		for range 1000 {
			var page map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(answered(method, fmt.Sprintf(`{%s,"limit":%d,"after":%s}`, params, limit, after)), &page))
			var items []map[string]any
			require.NoError(t, json.Unmarshal(page[member], &items))
			require.LessOrEqual(t, len(items), limit)
			all = append(all, items...)
			if after = string(page["nextCursor"]); after == "null" {
				return all
			}
		}
		t.Fatal("the list does not end")
		return nil
	}
	quantities := func(items []map[string]any) []any {
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = item["index"]
		}
		return out
	}
	sequence := func(first, count int) []any {
		out := make([]any, count)
		for i := range out {
			out[i] = jsonrpc.Quantity(uint64(first + i))
		}
		return out
	}
	lower := func(a execwire.Address) string { return jsonrpc.LowerAddress(common.Address(a)) }
	tx := func(hash common.Hash) string { return fmt.Sprintf(`"txHash":%q`, hash.Hex()) }

	t.Run("internal transactions", func(t *testing.T) {
		for _, limit := range []int{1, 2, 100} {
			require.Equal(t, sequence(1, 3), quantities(pages("idx_listInternalTransactions", "internalTransactions", tx(mixed), limit)))
		}
		for _, limit := range []int{7, 100} {
			require.Equal(t, sequence(5, children), quantities(pages("idx_listInternalTransactions", "internalTransactions", tx(many), limit)))
		}
		rows := pages("idx_listInternalTransactions", "internalTransactions", tx(mixed), 100)
		require.Equal(t, map[string]any{"index": "0x1", "parent": "0x0", "depth": "0x1", "type": "CALL", "from": lower(to), "to": lower(other),
			"value": "0x1", "gas": "0x64", "gasUsed": "0xa", "input": "0xab", "output": "0x", "error": nil, "reverted": false, "ancestorReverted": false}, rows[0])
		require.Nil(t, rows[1]["value"])
		require.Nil(t, rows[2]["to"])
		require.Equal(t, "out of gas", rows[2]["error"])
		require.JSONEq(t, `{"internalTransactions":[],"nextCursor":null}`, string(answered("idx_listInternalTransactions", "{"+tx(plain)+"}")))
		_ = refused("idx_listInternalTransactions", "{"+tx(legacy)+"}", jsonrpc.ExecutionCallsNotCollected)
		require.Equal(t, "null", string(answered("idx_listInternalTransactions", "{"+tx(common.Hash{0x99})+"}")))
	})

	t.Run("execution calls", func(t *testing.T) {
		of := func(address execwire.Address, first, last int) string {
			return fmt.Sprintf(`"address":%q,"fromBlock":"0x%x","toBlock":"0x%x"`, lower(address), first, last)
		}
		for _, limit := range []int{13, 100} {
			// Every frame of block 6 is from or to this address.
			require.Equal(t, sequence(0, len(frames)), quantities(pages("idx_listExecutionCalls", "calls", of(to, 6, 6), limit)))
		}
		rows := pages("idx_listExecutionCalls", "calls", of(from, 6, 6), 2)
		require.Len(t, rows, 3)
		require.Nil(t, rows[0]["parent"])
		require.Equal(t, "0x0", rows[0]["depth"])
		require.Equal(t, "0x6", rows[0]["blockNumber"])
		require.Equal(t, mixed.Hex(), rows[0]["transactionHash"])
		missing := refused("idx_listExecutionCalls", "{"+of(to, 6, 7)+"}", jsonrpc.ExecutionCallsNotCollected)
		require.Contains(t, fmt.Sprint(missing.Data), "missing")
	})

	t.Run("state", func(t *testing.T) {
		address := fmt.Sprintf(`"address":%q`, lower(holder))
		point := func(extra map[string]any) map[string]any {
			out := map[string]any{"address": lower(holder), "blockNumber": "0x7", "blockHash": common.Hash(ref2.Hash).Hex(),
				"stateRoot": common.Hash(stateRoot).Hex(), "generation": "0x1"}
			for k, v := range extra {
				out[k] = v
			}
			return out
		}
		object := func(method, params string) map[string]any {
			var out map[string]any
			require.NoError(t, json.Unmarshal(answered(method, params), &out))
			return out
		}
		require.Equal(t, point(map[string]any{"exists": true, "nonce": "0x3", "balance": "0xc8", "extra": "0x1",
			"codeHash": common.Hash(codeHash).Hex(), "storageRoot": common.Hash{5}.Hex()}),
			object("idx_getExecutionAccount", "{"+address+"}"))
		slot := common.Hash{31: 1}.Hex()
		require.Equal(t, point(map[string]any{"slot": slot, "value": common.Hash{31: 7}.Hex()}),
			object("idx_getExecutionStorage", fmt.Sprintf(`{%s,"slot":%q}`, address, slot)))
		require.Equal(t, point(map[string]any{"code": "0x6000"}), object("idx_getExecutionCode", "{"+address+"}"))
		// The baseline does not cover this account.
		e := refused("idx_getExecutionAccount", fmt.Sprintf(`{"address":%q}`, common.Address{0xbb}.Hex()), jsonrpc.IndexIncomplete)
		require.Equal(t, map[string]any{"feature": "execution.state"}, e.Data)
	})

	t.Run("balance", func(t *testing.T) {
		balance := func(account execwire.Address, block string) string {
			return fmt.Sprintf(`[%q,%q]`, lower(account), block)
		}
		for _, block := range []string{"0x5", "0x6", "0x7", "latest"} {
			require.JSONEq(t, `"0xc8"`, string(answered("eth_getBalance", balance(holder, block))), block)
		}
		require.JSONEq(t, fmt.Sprintf(`{"address":%q,"balance":"0xc8","blockNumber":"0x6","blockHash":%q}`, lower(holder), common.Hash(ref1.Hash).Hex()),
			string(answered("idx_getBalance", fmt.Sprintf(`{"address":%q,"block":"0x6"}`, lower(holder)))))
		require.Equal(t, "block not found", refused("eth_getBalance", balance(holder, "0x8"), jsonrpc.BlockNotFound).Message)
		require.Equal(t, "block not found", refused("eth_getBalance", balance(holder, "earliest"), jsonrpc.BlockNotFound).Message)
		// The baseline does not cover this account.
		require.Equal(t, "balance not available",
			refused("eth_getBalance", balance(execwire.Address{0xbb}, "latest"), jsonrpc.BalanceNotAvailable).Message)
	})

	t.Run("balance history, count and blocks", func(t *testing.T) {
		address := fmt.Sprintf(`"address":%q`, lower(holder))
		require.JSONEq(t, `{"entries":[{"blockNumber":"0x5","balance":"0xc8","delta":"0x0","transactionHash":null}],"nextCursor":null}`,
			string(answered("idx_listBalanceHistory", "{"+address+"}")))
		_ = refused("idx_listBalanceHistory", "{"+address+`,"fromBlock":"0x0"}`, jsonrpc.IndexIncomplete)
		_ = refused("idx_listBalanceHistory", "{"+address+`,"toBlock":"0x4"}`, jsonrpc.IndexIncomplete)
		require.JSONEq(t, `"0x4"`, string(answered("idx_countTransactions", `{}`)))
		blocks := pages("idx_listBlocks", "blocks", `"fromTimestamp":"0x6","toTimestamp":"0x7"`, 1)
		require.Len(t, blocks, 2)
	})

	t.Run("cursors after a rewind", func(t *testing.T) {
		var page struct {
			NextCursor string `json:"nextCursor"`
		}
		require.NoError(t, json.Unmarshal(answered("idx_listInternalTransactions", "{"+tx(many)+`,"limit":1}`), &page))
		require.NotEmpty(t, page.NextCursor)
		after := fmt.Sprintf(`,"limit":1,"after":%q}`, page.NextCursor)
		// A cursor of another transaction is no cursor of this list.
		_ = refused("idx_listInternalTransactions", "{"+tx(mixed)+after, jsonrpc.InvalidParams)
		calls := fmt.Sprintf(`{"address":%q,"fromBlock":"0x6","toBlock":"0x6"`, lower(to))
		var callPage struct {
			NextCursor string `json:"nextCursor"`
		}
		require.NoError(t, json.Unmarshal(answered("idx_listExecutionCalls", calls+`,"limit":1}`), &callPage))
		_ = refused("idx_listExecutionCalls", calls+fmt.Sprintf(`,"limit":2,"after":%q}`, callPage.NextCursor), jsonrpc.ExecutionCallCursorStale)

		_, err := st.BeginExecutionRewind(ctx, ref1, stateRoot)
		require.NoError(t, err)
		_ = refused("idx_getExecutionAccount", fmt.Sprintf(`{"address":%q}`, lower(holder)), jsonrpc.SnapshotUnavailable)
		_, err = st.ResumeExecutionRewind(ctx, nil, func(context.Context, execwire.Ref) error { return nil })
		require.NoError(t, err)
		_ = refused("idx_listInternalTransactions", "{"+tx(many)+after, jsonrpc.ExecutionCallCursorStale)
		require.Len(t, pages("idx_listInternalTransactions", "internalTransactions", tx(mixed), 100), 3)
	})
}

// An anchor at block 0 is read as block 0, not as the latest block.
func TestV2BalanceFromBlockZeroExecutionPostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	st, _, _ := internalTestStore(t, ctx)
	anchor := execwire.Ref{Generation: 1, Hash: execwire.Hash{1}}
	root := execwire.Hash{9}
	require.NoError(t, st.SetBlock(ctx, &model.Block{Hash: common.Hash(anchor.Hash), StateRoot: common.Hash(root)}))
	require.NoError(t, st.InitExecution(ctx, port.ExecutionConfig{Chain: execwire.Chain{ID: "8283", Genesis: anchor.Hash}, Anchor: anchor, AnchorRoot: root, PartitionBlocks: 100}))
	holder := execwire.Address{0xaa}
	account := execwire.Account{Exists: true, Balance: execwire.Word{31: 50}, CodeHash: execwire.Hash(types.EmptyCodeHash), StorageRoot: execwire.Hash(types.EmptyRootHash)}
	require.NoError(t, st.SeedExecution(ctx, port.ExecutionBaseline{Ref: anchor, Root: root,
		Accounts: []execwire.AccountChange{{Address: holder, Before: account, After: account, Baseline: true}}}))
	v2 := serveV2Postgres(t, ctx, st)
	for _, block := range []string{"earliest", "0x0", "latest"} {
		require.JSONEq(t, `"0x32"`, string(v2.answered("eth_getBalance", fmt.Sprintf(`[%q,%q]`, common.Address(holder).Hex(), block))), block)
	}
}

type countedBalanceSource struct{ calls int }

func (c *countedBalanceSource) BalanceAt(context.Context, common.Address, *big.Int) (*big.Int, error) {
	c.calls++
	return big.NewInt(7), nil
}

// Outside execution mode the balance comes from the records of balance.native.
func TestV2BalancePostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	st, _, _ := internalTestStore(t, ctx)
	for n := range uint64(4) {
		require.NoError(t, st.SetBlock(ctx, &model.Block{Number: n, Hash: common.Hash{byte(n + 1)}}))
		require.NoError(t, st.SetLatestHeight(ctx, n))
	}
	atZero, later, untouched := common.Address{0xd1}, common.Address{0xd3}, common.Address{0xd2}
	require.NoError(t, st.SetBalance(ctx, atZero, 0, big.NewInt(50)))
	require.NoError(t, st.UpdateBalance(ctx, atZero, 0, big.NewInt(5), common.Hash{1}))
	require.NoError(t, st.UpdateBalance(ctx, atZero, 2, big.NewInt(10), common.Hash{2}))
	require.NoError(t, st.SetBalance(ctx, later, 2, big.NewInt(100)))
	require.NoError(t, st.UpdateBalance(ctx, later, 2, big.NewInt(-40), common.Hash{3}))
	require.NoError(t, st.SetFeatureState(ctx, "balance.native", port.FeatureState{Active: true}))
	source := &countedBalanceSource{}
	st.SetGenesisBalanceResolver(source)
	v2 := serveV2Postgres(t, ctx, st)

	balance := func(account common.Address, block string) string {
		return fmt.Sprintf(`[%q,%q]`, account.Hex(), block)
	}
	for _, tc := range []struct {
		account     common.Address
		block, want string
	}{
		{atZero, "earliest", "0x37"}, {atZero, "0x1", "0x37"}, {atZero, "latest", "0x41"},
		{later, "earliest", "0x64"}, {later, "0x1", "0x64"}, {later, "0x2", "0x3c"}, {later, "latest", "0x3c"},
	} {
		require.JSONEq(t, `"`+tc.want+`"`, string(v2.answered("eth_getBalance", balance(tc.account, tc.block))), "%s %s", tc.account, tc.block)
	}
	v2.answered("idx_getBalance", fmt.Sprintf(`{"address":%q}`, later.Hex()))
	require.Equal(t, "balance not available", v2.refused("eth_getBalance", balance(untouched, "0x1"), jsonrpc.BalanceNotAvailable).Message)
	require.Equal(t, "block not found", v2.refused("eth_getBalance", balance(later, "0x4"), jsonrpc.BlockNotFound).Message)
	require.Zero(t, source.calls)
}
