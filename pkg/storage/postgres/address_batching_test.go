package postgres

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// TestAddressListReadsUseBatches: a page of 50 transactions of an address
// reads them, their receipts and their block times with one statement each,
// though the blocks are not consecutive.
func TestAddressListReadsUseBatches(t *testing.T) {
	const blocks, perBlock, page = 15, 4, 50
	ctx := context.Background()
	seed := newTestStore(t)
	sender := common.Address{1}
	for n := uint64(1); n <= blocks; n++ {
		h := 7 * n // no two blocks of the address are consecutive
		b := &model.Block{Number: h, Time: 1000 + h, Hash: crypto.Keccak256Hash([]byte{'b', byte(h)})}
		for i := 0; i < perBlock; i++ {
			b.Transactions = append(b.Transactions, &model.Transaction{
				Hash: crypto.Keccak256Hash([]byte{'t', byte(h), byte(i)}), From: sender, To: &common.Address{2},
				Value: new(big.Int), BlockHash: b.Hash, BlockNumber: h, Index: uint(i),
				Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
			})
		}
		require.NoError(t, seed.SetBlock(ctx, b))
		for i, tx := range b.Transactions {
			require.NoError(t, seed.SetReceipt(ctx, &model.Receipt{
				TxHash: tx.Hash, TxIndex: uint(i), BlockHash: b.Hash, BlockNumber: h,
				Status: 1, GasUsed: 21000, CumulativeGasUsed: 21000, Logs: []*model.Log{},
			}))
			require.NoError(t, seed.AddTransactionToAddressIndex(ctx, sender, tx.Hash))
		}
	}
	require.NoError(t, seed.SetLatestHeight(ctx, 7*blocks))

	catalog, err := query.CoreCatalog()
	require.NoError(t, err)
	opts := Options{DSN: testDSN(t), Schema: seed.schema, MaxConns: 4, Catalog: catalog}
	cfg, schema, err := poolConfig(opts)
	require.NoError(t, err)
	tracer := &statementTracer{}
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	s := newStore(pool, schema, opts)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.loadExecutionMode(ctx))
	handler, err := graphql.NewHandler(s, zap.NewNop())
	require.NoError(t, err)

	graphQL := func(field, args string) func(t *testing.T) int {
		return func(t *testing.T) int {
			res := handler.ExecuteQuery(`{ `+field+`(address: "`+sender.Hex()+`", `+args+`pagination: {limit: 50}) { nodes { hash blockTimestamp } pageInfo { endCursor } } }`, nil)
			require.Empty(t, res.Errors)
			nodes := res.Data.(map[string]interface{})[field].(map[string]interface{})["nodes"].([]interface{})
			for _, node := range nodes {
				require.NotNil(t, node.(map[string]interface{})["blockTimestamp"])
			}
			return len(nodes)
		}
	}
	for name, c := range map[string]struct {
		max  int64
		read func(t *testing.T) int
	}{
		// the address list, the transactions, the block times
		"transactionsByAddress": {3, graphQL("transactionsByAddress", "")},
		// the receipts, and the narrowed query in a transaction of its own
		// (begin, time limit, query, rollback) instead of the list
		"transactionsByAddressFiltered": {7, graphQL("transactionsByAddressFiltered", "filter: {fromBlock: \"0\", toBlock: \"1000\"}, ")},
		"port": {3, func(t *testing.T) int {
			got, next, err := s.GetTransactionsByAddressFiltered(ctx, sender, nil, port.FirstPage(page))
			require.NoError(t, err)
			require.NotEmpty(t, next)
			return len(got)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			before := tracer.all.Load()
			assert.Equal(t, page, c.read(t))
			t.Logf("statements: %d", tracer.all.Load()-before)
			assert.Equal(t, c.max, tracer.all.Load()-before)
		})
	}
}
