package postgres

import (
	"context"
	"math"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// A filtered address list answers as usual while the slot of relational reads
// is taken by slow queries and blocks are written on the same pool.
func TestFilteredAddressListUnderBusyPool(t *testing.T) {
	s := newTestStore(t)
	seedAddressList(t, 9, 25, s)
	filter := &port.TransactionFilter{TxType: port.TxTypeSent, FromBlock: 1, ToBlock: 25, SuccessOnly: true}
	want, wantNext := listPage(t, wholeListReads(s), filter, port.FirstPage(10))
	require.NotEmpty(t, want)

	lease, err := s.ReserveQueryReader(t.Context())
	require.NoError(t, err)
	defer lease.Close()

	slow := query.Spec{Root: "logs", Select: []query.Ref{ref("logs", "block_number")},
		OrderBy: []query.Order{{Column: ref("logs", "block_number")}, {Column: ref("logs", "tx_index")}, {Column: ref("logs", "log_index")}}, Limit: 1}
	unlock := lockTable(t, s, "logs")

	stop := make(chan struct{})
	var bg sync.WaitGroup
	for range 8 {
		bg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				c, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
				_, _, _ = s.QueryRows(c, slow)
				cancel()
			}
		})
	}
	waitingReads(t, s, 1)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	// New blocks are written on the same pool.
	wg.Go(func() {
		for h := uint64(100); h < 105; h++ {
			b := &model.Block{Number: h, Time: h, Hash: common.Hash{0xee, byte(h)}}
			assert.NoError(t, s.SetBlock(ctx, b))
		}
	})
	// The lists read through the connection reserved for the API.
	for range 20 {
		wg.Go(func() {
			items, next, err := s.GetTransactionsByAddressFiltered(lease.Context(ctx), listAddress, filter, port.FirstPage(10))
			if !assert.NoError(t, err) {
				return
			}
			var got []common.Hash
			for _, it := range items {
				got = append(got, it.Transaction.Hash)
			}
			assert.Equal(t, want, got)
			assert.Equal(t, wantNext, next)
		})
	}
	wg.Wait()
	close(stop)
	unlock()
	bg.Wait()
	assert.Empty(t, s.gate)
}

// The batched block, statistic and address reads inside an execution snapshot
// keep to its height while the next height is published.
func TestBatchedReadsInExecutionSnapshot(t *testing.T) {
	s, cfg, p := publicationFixture(t, 7)
	ctx := t.Context()
	sender := common.Address{0xa1}
	recv := common.Address{0xb2}
	token := common.Address{0xc3}
	makeBlockData := func(height uint64, hash common.Hash, tag byte) (*model.Block, []*model.Receipt) {
		tx := &model.Transaction{
			Hash: common.Hash{0x50, tag}, From: sender, To: &recv,
			Value: big.NewInt(100), GasPrice: big.NewInt(10), BlockHash: hash, BlockNumber: height, Index: 0,
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
		}
		b := &model.Block{Number: height, Time: 1000 + height, Miner: common.Address{0xd4}, GasLimit: 1_000_000, GasUsed: 21000,
			Hash: hash, StateRoot: common.Hash(cfg.AnchorRoot), Transactions: []*model.Transaction{tx}}
		r := &model.Receipt{TxHash: tx.Hash, TxIndex: 0, BlockHash: hash, BlockNumber: height, Status: 1, GasUsed: 21000,
			CumulativeGasUsed: 21000, EffectiveGasPrice: big.NewInt(10), Logs: []*model.Log{{
				Address: token,
				Topics: []common.Hash{common.HexToHash(port.ERC20TransferTopic),
					common.BytesToHash(recv.Bytes()), common.BytesToHash(sender.Bytes())},
				Data: common.BigToHash(big.NewInt(50)).Bytes(), BlockNumber: height, BlockHash: hash, TxHash: tx.Hash, TxIndex: 0,
			}}}
		return b, []*model.Receipt{r}
	}
	b0, r0 := makeBlockData(cfg.Anchor.Height, common.Hash(cfg.Anchor.Hash), 0)
	b1, r1 := makeBlockData(p.Ref.Height, common.Hash(p.Ref.Hash), 1)
	b1.ParentHash = common.Hash(p.Parent)
	b1.StateRoot = common.Hash(p.Root)

	// The anchor is published; the core rows of the next height are not yet.
	writeCore := func(b *model.Block, rs []*model.Receipt) {
		bdata, err := model.EncodeBlock(b)
		require.NoError(t, err)
		require.NoError(t, writeBlockRow(ctx, s.pool, b, bdata, false))
		require.NoError(t, writeBlockTransactions(ctx, s.pool, b, false))
		for _, r := range rs {
			rdata, err := model.EncodeReceipt(r)
			require.NoError(t, err)
			_, err = s.pool.Exec(ctx, `INSERT INTO receipts (tx_hash, block_number, tx_index, block_hash, status, data, gas_used)
				VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (tx_hash) DO UPDATE SET data=EXCLUDED.data, gas_used=EXCLUDED.gas_used`,
				r.TxHash.Bytes(), i64(r.BlockNumber), int64(r.TxIndex), r.BlockHash.Bytes(), i64(r.Status), rdata, receiptGasUsed(r))
			require.NoError(t, err)
		}
	}
	writeCore(b0, r0)
	_, err := s.pool.Exec(ctx, "INSERT INTO address_transactions (address, tx_hash) VALUES ($1, $2)", sender.Bytes(), b0.Transactions[0].Hash.Bytes())
	require.NoError(t, err)
	writeCore(b1, r1)

	filter := &port.TransactionFilter{TxType: port.TxTypeSent, FromBlock: 0, ToBlock: 1, SuccessOnly: true}
	checkAll := func(rctx context.Context, wantBlocks uint64, wantBalance int64) {
		t.Helper()
		blocks, err := s.GetBlocks(rctx, 0, 1)
		require.NoError(t, err)
		require.Len(t, blocks, int(wantBlocks))
		times, err := s.GetBlockTimes(rctx, []uint64{0, 1})
		require.NoError(t, err)
		require.Len(t, times, int(wantBlocks))
		rmap, err := s.GetReceiptsByBlockRange(rctx, 0, 1)
		require.NoError(t, err)
		require.Len(t, rmap, int(wantBlocks))
		gs, err := s.GetGasStatsByBlockRange(rctx, 0, 1)
		require.NoError(t, err)
		require.Equal(t, wantBlocks, gs.BlockCount)
		require.Equal(t, wantBlocks, gs.TransactionCount)
		ags, err := s.GetGasStatsByAddress(rctx, sender, 0, 1)
		require.NoError(t, err)
		require.Equal(t, wantBlocks, ags.TransactionCount)
		topGas, err := s.GetTopAddressesByGasUsed(rctx, 10, 0, 1)
		require.NoError(t, err)
		require.Len(t, topGas, 1)
		require.Equal(t, wantBlocks, topGas[0].TransactionCount)
		topTx, err := s.GetTopAddressesByTxCount(rctx, 10, 0, 1)
		require.NoError(t, err)
		require.Len(t, topTx, 1)
		require.Equal(t, wantBlocks, topTx[0].TransactionCount)
		miners, err := s.GetTopMiners(rctx, 10, 0, 1)
		require.NoError(t, err)
		require.Len(t, miners, 1)
		require.Equal(t, wantBlocks, miners[0].BlockCount)
		tb, err := s.GetTokenBalances(rctx, sender, "")
		require.NoError(t, err)
		require.Len(t, tb, 1)
		require.Equal(t, big.NewInt(wantBalance), tb[0].Balance)
		astats, err := s.GetAddressStats(rctx, sender)
		require.NoError(t, err)
		require.Equal(t, wantBlocks, astats.TotalTransactions)
		filtered, _, err := s.GetTransactionsByAddressFiltered(rctx, sender, filter, port.FirstPage(10))
		require.NoError(t, err)
		require.Len(t, filtered, int(wantBlocks))
	}

	require.NoError(t, s.ReadSnapshot(ctx, func(view context.Context) error {
		checkAll(view, 1, 50)
		// Publish the next height, with its address index entry, meanwhile.
		committed, err := s.CommitExecution(ctx, p, func(pubCtx context.Context) error {
			return s.AddTransactionToAddressIndex(pubCtx, sender, b1.Transactions[0].Hash)
		}, func(context.Context) error { return nil })
		require.NoError(t, err)
		require.True(t, committed)
		checkAll(view, 1, 50)
		return nil
	}))
	// A later snapshot sees both heights.
	require.NoError(t, s.ReadSnapshot(ctx, func(view context.Context) error {
		checkAll(view, 2, 100)
		return nil
	}))
}

// A read-only store (node.role api) answers lists and statistics the same at
// every step of the writer's fill of the filter columns. It fills nothing
// itself, and sees that the writer is done.
func TestReadOnlyStoreDuringColumnFill(t *testing.T) {
	const blocks = 30
	schema := newTestSchema(t)
	writer := openTestStore(t, schema, false)
	seedAddressList(t, 5, blocks, writer)
	gas := uint64(21000)
	filters := []*port.TransactionFilter{
		{TxType: port.TxTypeSent, FromBlock: 1, ToBlock: math.MaxUint64, SuccessOnly: true},
		{TxType: port.TxTypeSent, ToBlock: math.MaxUint64, MinValue: big.NewInt(1)},
		{TxType: port.TxTypeAll, ToBlock: math.MaxUint64, MethodID: "0x01020304"},
		{TxType: port.TxTypeAll, ToBlock: math.MaxUint64, MaxGasUsed: &gas},
	}
	var want [][]common.Hash
	for _, f := range filters {
		hashes, _ := listPage(t, writer, f, port.FirstPage(100))
		require.NotEmpty(t, hashes)
		want = append(want, hashes)
	}
	wantStats, err := writer.GetAddressStats(t.Context(), listAddress)
	require.NoError(t, err)
	wantGas, err := writer.GetGasStatsByBlockRange(t.Context(), 1, blocks)
	require.NoError(t, err)
	forgetColumns(t, writer, blocks)
	writer.filterComplete.Store(false) // the store saw them filled above

	api, err := Open(t.Context(), Options{DSN: testDSN(t), Schema: schema, MaxConns: 6, ReadOnly: true})
	require.NoError(t, err)
	t.Cleanup(func() { _ = api.Close() })
	assert.Equal(t, 3, cap(api.gate), "half of the connections, up to 4")
	step, err := api.FillFilterColumns(t.Context(), 100)
	require.NoError(t, err)
	assert.Equal(t, port.ColumnFillStep{}, step)
	requireComplete(t, api, false)

	// One round of reads per step runs while the step does, one after it.
	read := func() {
		for i, f := range filters {
			items, _, err := api.GetTransactionsByAddressFiltered(t.Context(), listAddress, f, port.FirstPage(100))
			if !assert.NoError(t, err) {
				return
			}
			got := []common.Hash{}
			for _, item := range items {
				got = append(got, item.Transaction.Hash)
			}
			assert.Equal(t, want[i], got, "filter %d", i)
		}
		stats, err := api.GetAddressStats(t.Context(), listAddress)
		assert.NoError(t, err)
		assert.Equal(t, wantStats, stats)
		gasStats, err := api.GetGasStatsByBlockRange(t.Context(), 1, blocks)
		assert.NoError(t, err)
		assert.Equal(t, wantGas, gasStats)
	}
	steps := 0
	for state := port.ColumnFillMore; state == port.ColumnFillMore; steps++ {
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(read)
		}
		state = fillStep(t, writer, 5).State
		wg.Wait()
		read()
		if state != port.ColumnFillMore {
			require.Equal(t, port.ColumnFillDone, state)
		}
	}
	assert.Greater(t, steps, 3, "the reads ran between steps")
	requireComplete(t, api, true)
}
