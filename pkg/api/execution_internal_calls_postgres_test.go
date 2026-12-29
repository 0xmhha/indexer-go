package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const (
	internalCallFields = `transactionHash blockNumber index type from to value gas gasUsed input output error depth`
	internalNewFields  = `callValue target reverted ancestorReverted`
)

// internalTestStore opens a fresh schema that is dropped when the test ends.
func internalTestStore(t *testing.T, ctx context.Context) (*postgres.Store, string, string) {
	t.Helper()
	dsn := os.Getenv("INDEXER_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set INDEXER_TEST_POSTGRES for fsync-on API integration")
	}
	schema := fmt.Sprintf("internal_api_%d", time.Now().UnixNano())
	st, err := postgres.Open(ctx, postgres.Options{DSN: dsn, Schema: schema, MaxConns: 4})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, st.Close())
		conn, e := pgx.Connect(context.Background(), dsn)
		require.NoError(t, e)
		defer func() { _ = conn.Close(context.Background()) }()
		_, e = conn.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		require.NoError(t, e)
	})
	return st, dsn, schema
}

// publishInternalBlock publishes one execution block. A nil frames list leaves
// its calls uncollected.
func publishInternalBlock(t *testing.T, ctx context.Context, st *postgres.Store, ref execwire.Ref, parent execwire.Hash, txs []common.Hash, frames []execwire.CallFrame) {
	t.Helper()
	from, to := common.Address{1}, common.Address{2}
	b := &model.Block{Number: ref.Height, Hash: common.Hash(ref.Hash), ParentHash: common.Hash(parent), StateRoot: common.Hash{8}, Time: ref.Height}
	var rs []*model.Receipt
	var steps []execwire.Step
	for i, hash := range txs {
		b.Transactions = append(b.Transactions, &model.Transaction{Hash: hash, From: from, To: &to, Value: big.NewInt(1), Gas: 60000, BlockNumber: ref.Height, BlockHash: b.Hash, Index: uint(i)})
		rs = append(rs, &model.Receipt{BlockNumber: ref.Height, BlockHash: b.Hash, TxHash: hash, TxIndex: uint(i), Status: 1, GasUsed: 21000})
		steps = append(steps, execwire.Step{Ordinal: uint32(i), Cause: execwire.Transaction, TxHash: execwire.Hash(hash), TxIndex: int32(i)})
	}
	steps = append(steps, execwire.Step{Ordinal: uint32(len(txs)), Cause: execwire.Finalize, TxIndex: -1})
	r := execwire.Result{Ref: ref, Parent: parent, Time: b.Time, StateRoot: execwire.Hash(b.StateRoot), ReceiptsRoot: execwire.Hash{4}, TxCount: uint32(len(txs)), BlockRLP: []byte{0xc0}, ReceiptsRLP: []byte{0xc0}, Steps: steps}
	if frames != nil {
		r.CallTraces = &execwire.CallTraces{Version: 1, Profile: "evm", Frames: frames}
	}
	raw, err := execwire.MarshalResult(r)
	require.NoError(t, err)
	digest := execwire.Hash(sha256.Sum256(raw))
	for _, writer := range port.ExecutionWriters() {
		p := port.ExecutionPart{Writer: writer, Ref: ref, Parent: parent, Digest: digest}
		require.NoError(t, st.WriteExecutionPart(ctx, p, func(ctx context.Context) error {
			switch writer {
			case port.ExecutionBlocks, port.ExecutionReceipts, port.ExecutionLogs:
				return st.ApplyExecutionCore(ctx, writer, b, rs)
			case port.ExecutionTransactions:
				if e := st.ApplyExecutionCore(ctx, writer, b, rs); e != nil {
					return e
				}
				return st.ApplyExecutionCalls(ctx, r, b, rs)
			}
			return nil
		}))
	}
	_, err = st.CommitExecution(ctx, port.ExecutionPublication{Ref: ref, Parent: parent, Digest: digest, Root: r.StateRoot, CallTraces: frames != nil}, func(context.Context) error { return nil }, func(context.Context) error { return nil })
	require.NoError(t, err)
}

func serveInternal(t *testing.T, ctx context.Context, st port.QueryStore) (gql func(string) string, rpc func(method, params string) string) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.ReserveQueryReader = true
	cfg.EnableRateLimit = false
	server, err := NewServer(cfg, zap.NewNop(), st)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop(context.Background())) })
	post := func(path, body string) string {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		server.Router().ServeHTTP(w, req.WithContext(ctx))
		return w.Body.String()
	}
	gql = func(query string) string {
		body, err := json.Marshal(map[string]string{"query": query})
		require.NoError(t, err)
		return post(cfg.GraphQLPath, string(body))
	}
	rpc = func(method, params string) string {
		return post(cfg.JSONRPCPath, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params))
	}
	return gql, rpc
}

// gqlRows returns data.internalTransactions of an answer without errors.
func gqlRows(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out struct {
		Data struct {
			Rows []map[string]any `json:"internalTransactions"`
		} `json:"data"`
		Errors []any `json:"errors"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &out), body)
	require.Empty(t, out.Errors, body)
	return out.Data.Rows
}

func rpcRows(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out struct {
		Result struct {
			Rows []map[string]any `json:"internals"`
		} `json:"result"`
		Error any `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &out), body)
	require.Nil(t, out.Error, body)
	return out.Result.Rows
}

func TestExecutionInternalTransactionsFromFrames(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	st, dsn, schema := internalTestStore(t, ctx)
	anchor := execwire.Ref{Generation: 1, Hash: execwire.Hash{1}}
	root := execwire.Hash{9}
	require.NoError(t, st.SetBlock(ctx, &model.Block{Hash: common.Hash(anchor.Hash), StateRoot: common.Hash(root)}))
	require.NoError(t, st.InitExecution(ctx, port.ExecutionConfig{Chain: execwire.Chain{ID: "8283", Genesis: anchor.Hash}, Anchor: anchor, AnchorRoot: root, PartitionBlocks: 2}))
	require.NoError(t, st.SeedExecution(ctx, port.ExecutionBaseline{Ref: anchor, Root: root}))

	mixed, many, plain, legacy := common.Hash{0x11}, common.Hash{0x12}, common.Hash{0x13}, common.Hash{0x21}
	from, to, other := execwire.Address{1}, execwire.Address{2}, execwire.Address{3}
	one, seven := execwire.Word{31: 1}, execwire.Word{31: 7}
	frame := func(tx common.Hash, index uint32, parent int32, typ string, target *execwire.Address, value *execwire.Word, failure string) execwire.CallFrame {
		return execwire.CallFrame{TransactionHash: execwire.Hash(tx), TransactionIndex: index, Parent: parent, Type: typ, From: to, To: target, Value: value, Gas: 100, GasUsed: 10, Input: []byte{0xab}, Output: []byte{}, Error: failure}
	}
	rootFrame := func(tx common.Hash, index uint32) execwire.CallFrame {
		return execwire.CallFrame{TransactionHash: execwire.Hash(tx), TransactionIndex: index, Parent: -1, Type: "CALL", From: from, To: &to, Value: &one, Gas: 60000, GasUsed: 21000, Input: []byte{}, Output: []byte{}}
	}
	frames := []execwire.CallFrame{
		rootFrame(mixed, 0),
		frame(mixed, 0, 0, "CALL", &other, &seven, ""),
		frame(mixed, 0, 0, "CALL", &other, &seven, "execution reverted"),
		frame(mixed, 0, 2, "STATICCALL", &other, nil, ""),
		frame(mixed, 0, 0, "CREATE", nil, &one, "out of gas"),
		rootFrame(many, 1),
	}
	const children = 300 // more than one page of the frame reader
	for i := range children {
		f := frame(many, 1, 5, "CALL", &other, &one, "")
		f.Gas = uint64(1000 + i)
		frames = append(frames, f)
	}
	frames = append(frames, rootFrame(plain, 2))
	ref1 := execwire.Ref{Generation: 1, Height: 1, Hash: execwire.Hash{2}}
	ref2 := execwire.Ref{Generation: 1, Height: 2, Hash: execwire.Hash{3}}
	publishInternalBlock(t, ctx, st, ref1, anchor.Hash, []common.Hash{mixed, many, plain}, frames)
	publishInternalBlock(t, ctx, st, ref2, ref1.Hash, []common.Hash{legacy}, nil)

	gql, rpc := serveInternal(t, ctx, st)
	list := func(tx common.Hash, fields string) string {
		return gql(fmt.Sprintf(`{internalTransactions(transactionHash:%q){%s}}`, tx.Hex(), fields))
	}
	rpcList := func(tx common.Hash) string {
		return rpc("getInternalTransactions", fmt.Sprintf(`{"txHash":%q}`, tx.Hex()))
	}

	t.Run("graphql rows", func(t *testing.T) {
		rows := gqlRows(t, list(mixed, internalCallFields))
		require.Len(t, rows, 4, "the root frame is not an internal transaction")
		require.Equal(t, map[string]any{"transactionHash": mixed.Hex(), "blockNumber": "1", "index": float64(0), "type": "CALL",
			"from": common.Address(to).Hex(), "to": common.Address(other).Hex(), "value": "7", "gas": "100", "gasUsed": "10",
			"input": "0xab", "output": "0x", "error": nil, "depth": float64(1)}, rows[0])
		require.Equal(t, "execution reverted", rows[1]["error"])
		require.Equal(t, "STATICCALL", rows[2]["type"])
		require.Equal(t, float64(2), rows[2]["depth"])
		require.Nil(t, rows[2]["error"], "a reverted ancestor is not an error text")
		require.Equal(t, "0", rows[2]["value"])
		require.Equal(t, "out of gas", rows[3]["error"])
		require.Equal(t, common.Address{}.Hex(), rows[3]["to"])
		require.Equal(t, float64(3), rows[3]["index"])
	})

	t.Run("graphql flags", func(t *testing.T) {
		rows := gqlRows(t, list(mixed, internalNewFields))
		require.Len(t, rows, 4)
		require.Equal(t, map[string]any{"callValue": "7", "target": common.Address(other).Hex(), "reverted": false, "ancestorReverted": false}, rows[0])
		require.Equal(t, map[string]any{"callValue": "7", "target": common.Address(other).Hex(), "reverted": true, "ancestorReverted": false}, rows[1])
		require.Equal(t, map[string]any{"callValue": nil, "target": common.Address(other).Hex(), "reverted": true, "ancestorReverted": true}, rows[2])
		require.Equal(t, map[string]any{"callValue": "1", "target": nil, "reverted": true, "ancestorReverted": false}, rows[3])
	})

	t.Run("jsonrpc rows", func(t *testing.T) {
		rows := rpcRows(t, rpcList(mixed))
		require.Len(t, rows, 4)
		require.Equal(t, map[string]any{"transactionHash": mixed.Hex(), "blockNumber": "1", "index": float64(0), "type": "CALL",
			"from": common.Address(to).Hex(), "to": common.Address(other).Hex(), "value": "7", "gas": "100", "gasUsed": "10",
			"input": "0xab", "output": "0x", "depth": float64(1), "reverted": false, "ancestorReverted": false}, rows[0])
		require.Equal(t, "STATICCALL", rows[2]["type"])
		require.Contains(t, rows[2], "value")
		require.Nil(t, rows[2]["value"])
		require.NotContains(t, rows[2], "error")
		require.Equal(t, true, rows[2]["ancestorReverted"])
		require.Contains(t, rows[3], "to")
		require.Nil(t, rows[3]["to"])
	})

	t.Run("more calls than one reader page", func(t *testing.T) {
		for _, rows := range [][]map[string]any{gqlRows(t, list(many, "index gas")), rpcRows(t, rpcList(many))} {
			require.Len(t, rows, children)
			for i, row := range rows {
				require.Equal(t, float64(i), row["index"])
				require.Equal(t, fmt.Sprint(1000+i), row["gas"])
			}
		}
	})

	t.Run("empty lists and the collection field", func(t *testing.T) {
		for _, c := range []struct {
			tx        common.Hash
			collected bool
		}{{plain, true}, {legacy, false}, {common.Hash{0x99}, false}, {common.Hash{}, false}} {
			require.Empty(t, gqlRows(t, list(c.tx, "index")), c.tx.Hex())
			require.Empty(t, rpcRows(t, rpcList(c.tx)), c.tx.Hex())
			require.JSONEq(t, fmt.Sprintf(`{"data":{"internalTransactionsCollected":%t}}`, c.collected),
				gql(fmt.Sprintf(`{internalTransactionsCollected(transactionHash:%q)}`, c.tx.Hex())), c.tx.Hex())
		}
		require.JSONEq(t, `{"data":{"internalTransactionsCollected":true}}`,
			gql(fmt.Sprintf(`{internalTransactionsCollected(transactionHash:%q)}`, mixed.Hex())))
	})

	t.Run("address lists stay uncollected", func(t *testing.T) {
		require.JSONEq(t, `{"data":{"internalTransactionsByAddress":{"nodes":[],"totalCount":0,"collected":false}}}`,
			gql(fmt.Sprintf(`{internalTransactionsByAddress(address:%q,isFrom:true){nodes{index} totalCount collected}}`, common.Address(to).Hex())))
		require.Empty(t, rpcRows(t, rpc("getInternalTransactionsByAddress", fmt.Sprintf(`{"address":%q,"isFrom":true}`, common.Address(to).Hex()))))
	})

	t.Run("damaged and missing rows", func(t *testing.T) {
		conn, err := pgx.Connect(ctx, dsn)
		require.NoError(t, err)
		defer func() { _ = conn.Close(context.Background()) }()
		table := pgx.Identifier{schema, "exec_call_frames"}.Sanitize()
		check := func() {
			t.Helper()
			for _, answer := range []string{list(mixed, "index"), gql(fmt.Sprintf(`{internalTransactionsCollected(transactionHash:%q)}`, mixed.Hex()))} {
				require.Contains(t, answer, `"message":"internal error"`)
				require.NotContains(t, answer, "execution")
			}
			answer := rpcList(mixed)
			require.Contains(t, answer, `"code":-32603`)
			require.Contains(t, answer, `"data":"internal error"`)
		}
		var digest []byte
		require.NoError(t, conn.QueryRow(ctx, "SELECT row_digest FROM "+table+" WHERE height=1 AND ordinal=1").Scan(&digest))
		_, err = conn.Exec(ctx, "UPDATE "+table+" SET row_digest=$1 WHERE height=1 AND ordinal=1", make([]byte, 32))
		require.NoError(t, err)
		check()
		_, err = conn.Exec(ctx, "UPDATE "+table+" SET row_digest=$1 WHERE height=1 AND ordinal=1", digest)
		require.NoError(t, err)
		require.Len(t, gqlRows(t, list(mixed, "index")), 4)
		// The last frame of the block, so that the count no longer matches.
		_, err = conn.Exec(ctx, "DELETE FROM "+table+" WHERE height=1 AND ordinal=$1", len(frames)-1)
		require.NoError(t, err)
		check()
	})

	t.Run("store failure", func(t *testing.T) {
		conn, err := pgx.Connect(ctx, dsn)
		require.NoError(t, err)
		defer func() { _ = conn.Close(context.Background()) }()
		_, err = conn.Exec(ctx, "ALTER TABLE "+pgx.Identifier{schema, "exec_call_frames"}.Sanitize()+" RENAME TO moved_frames")
		require.NoError(t, err)
		answer := list(mixed, "index")
		require.Contains(t, answer, `"message":"internal error"`)
		require.NotContains(t, answer, `"index"`)
		answer = rpcList(mixed)
		require.Contains(t, answer, `"code":-32603`)
		require.Contains(t, answer, "failed to get internal transactions")
		require.NotContains(t, answer, "exec_call_frames")
	})
}

// Outside execution mode the two lists answer from the store's own table as
// before, and nothing claims to be collected.
func TestInternalTransactionsOutsideExecutionPostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	st, _, _ := internalTestStore(t, ctx)
	tx := common.Hash{0x31}
	require.NoError(t, st.SaveInternalTransactions(ctx, tx, []*port.InternalTransaction{{TransactionHash: tx, BlockNumber: 1, Type: "CALL", From: common.Address{1}, To: common.Address{2}, Value: big.NewInt(5), Depth: 1}}))
	gql, rpc := serveInternal(t, ctx, st)
	rows := gqlRows(t, gql(fmt.Sprintf(`{internalTransactions(transactionHash:%q){value to reverted ancestorReverted callValue target}}`, tx.Hex())))
	require.Equal(t, []map[string]any{{"value": "5", "to": common.Address{2}.Hex(), "reverted": nil, "ancestorReverted": nil, "callValue": "5", "target": common.Address{2}.Hex()}}, rows)
	rpcAnswer := rpcRows(t, rpc("getInternalTransactions", fmt.Sprintf(`{"txHash":%q}`, tx.Hex())))
	require.Len(t, rpcAnswer, 1)
	require.NotContains(t, rpcAnswer[0], "reverted")
	require.JSONEq(t, `{"data":{"internalTransactionsCollected":false}}`, gql(fmt.Sprintf(`{internalTransactionsCollected(transactionHash:%q)}`, tx.Hex())))
}
