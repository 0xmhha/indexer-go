package celrule_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly/celrule"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
)

// newStore opens a store in a schema of its own, dropped after the test.
func newStore(t *testing.T) *postgres.Store {
	t.Helper()
	dsn := os.Getenv("INDEXER_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set INDEXER_TEST_POSTGRES to a PostgreSQL database to test the windows")
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	schema := "t_" + hex.EncodeToString(b[:])
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), dsn)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(context.Background()) }()
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	})
	s, err := postgres.Open(context.Background(), postgres.Options{DSN: dsn, Schema: schema, MaxConns: 4})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// The windows read from PostgreSQL, over more rows than one page holds.
func TestWindowsOnPostgres(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	alice, bob := common.HexToAddress("0xa1"), common.HexToAddress("0xb0")
	wei := new(big.Int).Exp(big.NewInt(10), big.NewInt(30), nil)

	// Block 10+i holds counts[i] transactions from alice of 1e30 wei each;
	// every tenth one failed.
	counts := []int{250, 450, 0, 300}
	hashes := make([]common.Hash, len(counts))
	id := 0
	for i, n := range counts {
		number := uint64(10 + i)
		block := &model.Block{Number: number, Hash: common.BigToHash(big.NewInt(int64(number))), Time: number}
		if i > 0 {
			block.ParentHash = hashes[i-1]
		}
		hashes[i] = block.Hash
		receipts := make([]*model.Receipt, n)
		for j := range n {
			id++
			tx := &model.Transaction{Hash: common.BigToHash(big.NewInt(int64(1000 + id))), From: alice, To: &bob, Value: wei}
			block.Transactions = append(block.Transactions, tx)
			status := uint64(model.ReceiptStatusSuccessful)
			if j%10 == 0 {
				status = model.ReceiptStatusFailed
			}
			receipts[j] = &model.Receipt{TxHash: tx.Hash, TxIndex: uint(j), BlockNumber: number, BlockHash: block.Hash,
				Status: status, GasUsed: 21000}
		}
		require.NoError(t, s.SetBlock(ctx, block))
		for _, r := range receipts {
			require.NoError(t, s.SetReceipt(ctx, r))
		}
	}

	c, err := celrule.NewCompiler(celrule.DefaultCacheSize)
	require.NoError(t, err)
	source := celrule.NewRelationalSource(s)
	at := celrule.Block{Number: 13, Hash: hashes[3], Time: 13}
	for _, src := range []string{
		`windowAvg("tx_count", 3) == "233"`,
		`windowAvg("failed_tx_count", 3) == "23"`,
		`windowAvg("gas_used", 3) == "4900000"`,
		// (225 + 405 + 0) successful transactions of 1e30 wei in 3 blocks.
		`windowAvg("native_value", 3) == "210000000000000000000000000000000"`,
		`zScore("tx_count", 3) > 0 && zScore("tx_count", 3) < 1000000`,
		`txCountInWindow("0x00000000000000000000000000000000000000a1", 3) == 700`,
		`txCountInWindow("0x00000000000000000000000000000000000000B0", 1000) == 700`,
		`windowAvg("tx_count", 1000) == "233"`,
	} {
		r, err := c.Compile(src)
		require.NoError(t, err, src)
		holds, err := r.Eval(ctx, source, 1, at)
		require.NoError(t, err, src)
		assert.True(t, holds, src)
	}

	missing := celrule.Block{Number: 14, Hash: common.BigToHash(big.NewInt(14))}
	_, err = source.Series(ctx, missing, celrule.MetricTxCount, 2)
	assert.ErrorIs(t, err, celrule.ErrBlockChanged)
}
