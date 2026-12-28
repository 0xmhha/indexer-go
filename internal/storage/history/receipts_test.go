package history

import (
	"context"
	"math/big"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// blockSource holds block 0 and the receipts listed for it.
type blockSource struct {
	port.BlockReader
	txs      []*model.Transaction
	receipts []*model.Receipt
}

func (s *blockSource) GetLatestHeight(context.Context) (uint64, error) { return 0, nil }

func (s *blockSource) GetBlock(context.Context, uint64) (*model.Block, error) {
	return &model.Block{Miner: common.Address{9}, Transactions: s.txs}, nil
}

func (s *blockSource) GetBlocks(ctx context.Context, _, _ uint64) ([]*model.Block, error) {
	b, err := s.GetBlock(ctx, 0)
	return []*model.Block{b}, err
}

func (s *blockSource) GetReceiptsByBlockNumber(context.Context, uint64) ([]*model.Receipt, error) {
	return s.receipts, nil
}

// rangeBlockSource is a blockSource that reads receipts by range.
type rangeBlockSource struct{ *blockSource }

func (s rangeBlockSource) GetReceiptsByBlockRange(context.Context, uint64, uint64) (map[uint64][]*model.Receipt, error) {
	return map[uint64][]*model.Receipt{0: s.receipts}, nil
}

// bothSources runs test on a source without and with ReceiptRangeReader.
func bothSources(t *testing.T, s *blockSource, test func(t *testing.T, s Source)) {
	t.Helper()
	t.Run("single", func(t *testing.T) { test(t, s) })
	t.Run("range", func(t *testing.T) { test(t, rangeBlockSource{s}) })
}

// TestStatisticsPairReceiptsByHash: every statistic counts a transaction
// with its own receipt, and leaves out a transaction that has none.
func TestStatisticsPairReceiptsByHash(t *testing.T) {
	// Transaction i has its own sender, gas 1000*(i+1) and price i+1.
	const n = 3
	txs := make([]*model.Transaction, n)
	all := make([]*model.Receipt, n)
	for i := range n {
		txs[i] = &model.Transaction{Hash: common.Hash{byte(i + 1)}, From: common.Address{byte(i + 1)}, GasPrice: big.NewInt(int64(i + 1))}
		all[i] = &model.Receipt{TxHash: txs[i].Hash, GasUsed: uint64(1000 * (i + 1))}
	}
	for name, c := range map[string]struct {
		receipts []*model.Receipt
		paid     []int // transactions that have a receipt
		count    uint64
	}{
		"all":            {receipts: all, paid: []int{0, 1, 2}, count: 3},
		"missing first":  {receipts: []*model.Receipt{all[1], all[2]}, paid: []int{1, 2}, count: 2},
		"missing middle": {receipts: []*model.Receipt{all[0], all[2]}, paid: []int{0, 2}, count: 2},
		"missing last":   {receipts: []*model.Receipt{all[0], all[1]}, paid: []int{0, 1}, count: 2},
		"other order":    {receipts: []*model.Receipt{all[2], all[0], all[1]}, paid: []int{0, 1, 2}, count: 3},
		"nil receipt":    {receipts: []*model.Receipt{all[0], nil, all[2]}, paid: []int{0, 2}, count: 3},
		"none":           {receipts: []*model.Receipt{}},
	} {
		t.Run(name, func(t *testing.T) {
			bothSources(t, &blockSource{txs: txs, receipts: c.receipts}, func(t *testing.T, s Source) {
				ctx := t.Context()
				var gasUsed []port.AddressGasStats
				var activity []port.AddressActivityStats
				priceSum, fees := int64(0), int64(0)
				for _, i := range c.paid {
					gas := uint64(1000 * (i + 1))
					fee := int64(1000 * (i + 1) * (i + 1))
					gasUsed = append(gasUsed, port.AddressGasStats{Address: txs[i].From, TotalGasUsed: gas,
						TransactionCount: 1, AverageGasPerTx: gas, TotalFeesPaid: big.NewInt(fee)})
					activity = append(activity, port.AddressActivityStats{Address: txs[i].From, TransactionCount: 1, TotalGasUsed: gas})
					priceSum += int64(i + 1)
					fees += fee
				}

				byRange, err := GasStatsByBlockRange(ctx, s, 0, 0)
				require.NoError(t, err)
				require.Equal(t, c.count, byRange.TransactionCount)
				average := int64(0)
				if len(c.paid) > 0 {
					average = priceSum / int64(len(c.paid))
				}
				require.Equal(t, big.NewInt(average).String(), byRange.AverageGasPrice.String())

				for i, tx := range txs {
					got, err := GasStatsByAddress(ctx, s, tx.From, 0, 0)
					require.NoError(t, err)
					if !slices.Contains(c.paid, i) {
						require.Zero(t, got.TransactionCount)
						require.Zero(t, got.TotalGasUsed)
						continue
					}
					require.Equal(t, gasUsed[slices.Index(c.paid, i)], *got)
				}

				top, err := TopAddressesByGasUsed(ctx, s, 10, 0, 0)
				require.NoError(t, err)
				require.ElementsMatch(t, gasUsed, top)

				active, err := TopAddressesByTxCount(ctx, s, 10, 0, 0)
				require.NoError(t, err)
				require.ElementsMatch(t, activity, active)

				miners, err := TopMiners(ctx, s, 10, 0, 0)
				require.NoError(t, err)
				require.Len(t, miners, 1)
				require.Equal(t, big.NewInt(fees).String(), miners[0].TotalRewards.String())
			})
		})
	}
}

// TestMinerFeesUsePaidPrice: the fees of a miner's blocks are counted at the
// price each transaction paid, as in the address statistics.
func TestMinerFeesUsePaidPrice(t *testing.T) {
	for name, c := range map[string]struct {
		tx        model.Transaction
		effective *big.Int
		want      int64
	}{
		"effective below the price": {tx: model.Transaction{GasPrice: big.NewInt(7), GasFeeCap: big.NewInt(7)}, effective: big.NewInt(3), want: 30},
		"no gas price":              {effective: big.NewInt(3), want: 30},
		"no effective price":        {tx: model.Transaction{GasPrice: big.NewInt(5)}, want: 50},
		"fee cap only":              {tx: model.Transaction{GasFeeCap: big.NewInt(4)}, want: 40},
		"no price at all":           {want: 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := &blockSource{txs: []*model.Transaction{&c.tx},
				receipts: []*model.Receipt{{GasUsed: 10, EffectiveGasPrice: c.effective}}}
			bothSources(t, s, func(t *testing.T, s Source) {
				miners, err := TopMiners(t.Context(), s, 10, 0, 0)
				require.NoError(t, err)
				require.Len(t, miners, 1)
				require.Equal(t, big.NewInt(c.want).String(), miners[0].TotalRewards.String())
			})
		})
	}
}

// TestTokenBalancesCountERC20Transfers: only Transfer logs with three topics
// move a balance, and a transfer to oneself moves nothing.
func TestTokenBalancesCountERC20Transfers(t *testing.T) {
	self, other, token := common.Address{1}, common.Address{2}, common.Address{3}
	topic := func(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }
	amount := func(v int64) []byte { return common.BigToHash(big.NewInt(v)).Bytes() }
	transfer := func(from, to common.Address, data []byte, more ...common.Hash) *model.Log {
		return &model.Log{Address: token, Data: data, Topics: append([]common.Hash{transferTopic, topic(from), topic(to)}, more...)}
	}
	received := transfer(other, self, amount(10))
	for name, c := range map[string]struct {
		logs []*model.Log
		// before is what the block's receipts hold before the logs' receipt.
		before []*model.Receipt
		want   int64
	}{
		"received":              {logs: []*model.Log{received}, want: 10},
		"nil receipt":           {logs: []*model.Log{received}, before: []*model.Receipt{nil}, want: 10},
		"sent":                  {logs: []*model.Log{received, transfer(self, other, amount(4))}, want: 6},
		"to oneself":            {logs: []*model.Log{received, transfer(self, self, amount(4))}, want: 10},
		"only to oneself":       {logs: []*model.Log{transfer(self, self, amount(4))}},
		"four topics with data": {logs: []*model.Log{received, transfer(other, self, amount(5), common.Hash{31: 7})}, want: 10},
		"short data":            {logs: []*model.Log{received, transfer(other, self, []byte{1})}, want: 10},
		"longer data":           {logs: []*model.Log{transfer(other, self, append(amount(8), amount(9)...))}, want: 8},
	} {
		t.Run(name, func(t *testing.T) {
			s := &blockSource{receipts: append(c.before, &model.Receipt{Logs: c.logs})}
			bothSources(t, s, func(t *testing.T, s Source) {
				got, err := TokenBalances(t.Context(), s, self, "", NativeCoin{}, nil)
				require.NoError(t, err)
				if c.want == 0 {
					require.Empty(t, got)
					return
				}
				require.Len(t, got, 1)
				require.Equal(t, big.NewInt(c.want).String(), got[0].Balance.String())
			})
		})
	}
}

// TestEachPaidAllocatesNothingInOrder: receipts that line up with their
// transactions are paired without building a map.
func TestEachPaidAllocatesNothingInOrder(t *testing.T) {
	txs := []*model.Transaction{{Hash: common.Hash{1}}, {Hash: common.Hash{2}}}
	receipts := []*model.Receipt{{TxHash: common.Hash{1}}, {TxHash: common.Hash{2}}}
	require.Zero(t, testing.AllocsPerRun(100, func() {
		eachPaid(txs, receipts, func(*model.Transaction, *model.Receipt) {})
	}))
}
