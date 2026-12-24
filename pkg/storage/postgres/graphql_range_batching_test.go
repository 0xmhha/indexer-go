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

// blockReadTracer counts, besides what statementTracer does, the statements
// reading blocks.
type blockReadTracer struct {
	statementTracer
	blocks atomic.Int64
}

func (c *blockReadTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "exec_visible_blocks") {
		c.blocks.Add(1)
	}
	return c.statementTracer.TraceQueryStart(ctx, conn, data)
}

// TestGraphQLReadsBlockRangesInChunks: a query over a range of blocks reads
// them up to 64 heights per statement, not one.
func TestGraphQLReadsBlockRangesInChunks(t *testing.T) {
	const blocks = 130
	ctx := context.Background()
	seed := newTestStore(t)
	for h := uint64(0); h <= blocks; h++ {
		b := &model.Block{Number: h, Time: 1000 + h, Hash: crypto.Keccak256Hash([]byte{'b', byte(h)})}
		b.Transactions = []*model.Transaction{{
			Hash: crypto.Keccak256Hash([]byte{'t', byte(h)}), From: common.Address{1}, To: &common.Address{2},
			Value: new(big.Int), BlockHash: b.Hash, BlockNumber: h,
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
		}}
		require.NoError(t, seed.SetBlock(ctx, b))
	}
	require.NoError(t, seed.SetLatestHeight(ctx, blocks))

	opts := Options{DSN: testDSN(t), Schema: seed.schema, MaxConns: 4}
	cfg, schema, err := poolConfig(opts)
	require.NoError(t, err)
	tracer := &blockReadTracer{}
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	s := newStore(pool, schema, opts)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.loadExecutionMode(ctx))
	handler, err := graphql.NewHandler(s, zap.NewNop())
	require.NoError(t, err)

	for _, tc := range []struct {
		name, query string
		statements  int64
	}{
		// 100 blocks, the limit of blocksRange: 64 and 36.
		{"blocksRange", `{ blocksRange(startNumber: "1", endNumber: "100") { count blocks { number } } }`, 2},
		// 130 blocks: 64, 64 and 2.
		{"transactions in range", `{ transactions(filter: {blockNumberFrom: "1", blockNumberTo: "130"}) { totalCount } }`, 3},
		// No block matches, so all 131 are read: 1, 2, 4, 8, 16, 32, 64, 4.
		{"recent transactions", `{ transactions(filter: {type: 2}) { totalCount } }`, 8},
		// A page the newest blocks fill: 1 and 2.
		{"recent transactions, small page", `{ transactions(pagination: {limit: 1}, filter: {type: 0}) { nodes { hash } } }`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := tracer.blocks.Load()
			res := handler.ExecuteQuery(tc.query, nil)
			require.Empty(t, res.Errors)
			assert.Equal(t, tc.statements, tracer.blocks.Load()-before)
		})
	}

	// A block that cannot be decoded is left out; its chunk is read again
	// block by block.
	_, err = pool.Exec(ctx, "UPDATE blocks SET data = $1 WHERE number = 50", []byte("undecodable"))
	require.NoError(t, err)
	before := tracer.blocks.Load()
	res := handler.ExecuteQuery(`{ blocksRange(startNumber: "1", endNumber: "100") { count } }`, nil)
	require.Empty(t, res.Errors)
	assert.Equal(t, 99, res.Data.(map[string]interface{})["blocksRange"].(map[string]interface{})["count"])
	// Two chunks, and the 64 heights of the first one by one.
	assert.Equal(t, int64(2+64), tracer.blocks.Load()-before)
}
