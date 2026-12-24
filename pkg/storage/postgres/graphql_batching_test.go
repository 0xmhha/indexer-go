package postgres

import (
	"context"
	"math/big"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// statementTracer counts the statements sent, and those reading receipts.
type statementTracer struct{ all, receipts atomic.Int64 }

func (c *statementTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	c.all.Add(1)
	if strings.Contains(data.SQL, "exec_visible_receipts") {
		c.receipts.Add(1)
	}
	return ctx
}

func (c *statementTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestGraphQLReadsReceiptsInOneStatement: a page of 50 blocks with their
// transactions and receipts reads the receipts with one statement.
func TestGraphQLReadsReceiptsInOneStatement(t *testing.T) {
	const blocks, perBlock = 50, 4
	const maxStatements = 4 // however many blocks and transactions are answered
	ctx := context.Background()
	seed := newTestStore(t)
	for h := uint64(1); h <= blocks; h++ {
		b := &model.Block{Number: h, Time: 1000 + h, Hash: crypto.Keccak256Hash([]byte{'b', byte(h)})}
		for i := 0; i < perBlock; i++ {
			to := &common.Address{2}
			if i == 0 {
				to = nil // a contract creation
			}
			b.Transactions = append(b.Transactions, &model.Transaction{
				Hash: crypto.Keccak256Hash([]byte{'t', byte(h), byte(i)}), From: common.Address{1}, To: to,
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
		}
	}
	require.NoError(t, seed.SetLatestHeight(ctx, blocks))

	opts := Options{DSN: testDSN(t), Schema: seed.schema, MaxConns: 4}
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

	all, receipts := tracer.all.Load(), tracer.receipts.Load()
	res := handler.ExecuteQuery(`{ blocks(pagination: {limit: 50}) { nodes { transactions { hash contractAddress receipt { status } } } } }`, nil)
	require.Empty(t, res.Errors)
	nodes := res.Data.(map[string]interface{})["blocks"].(map[string]interface{})["nodes"].([]interface{})
	require.Len(t, nodes, blocks)
	found := 0
	for _, node := range nodes {
		for _, tx := range node.(map[string]interface{})["transactions"].([]interface{}) {
			if tx.(map[string]interface{})["receipt"] != nil {
				found++
			}
		}
	}
	t.Logf("statements: %d, of them reading receipts: %d; receipts answered: %d",
		tracer.all.Load()-all, tracer.receipts.Load()-receipts, found)
	assert.Equal(t, blocks*perBlock, found)
	assert.LessOrEqual(t, tracer.all.Load()-all, int64(maxStatements))
	assert.Equal(t, int64(1), tracer.receipts.Load()-receipts)

	// blocksRange with includeReceipts read the receipts one by one.
	all, receipts = tracer.all.Load(), tracer.receipts.Load()
	res = handler.ExecuteQuery(`{ blocksRange(startNumber: "1", endNumber: "50", includeReceipts: true) { blocks { transactions { contractAddress receipt { status } } } } }`, nil)
	require.Empty(t, res.Errors)
	t.Logf("blocksRange statements: %d, of them reading receipts: %d", tracer.all.Load()-all, tracer.receipts.Load()-receipts)
	assert.Equal(t, int64(1), tracer.receipts.Load()-receipts)
}
