package postgres

import (
	"context"
	"errors"
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/storage/history"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var statisticsAccounts = []common.Address{{1}, {2}, {3}, {4}}

// statisticsStore is what the statistics tests write to and read from.
type statisticsStore interface {
	port.BlockReader
	port.HistoricalReader
	SetBlock(context.Context, *model.Block) error
	SetReceipt(context.Context, *model.Receipt) error
	SetLatestHeight(context.Context, uint64) error
	GetLatestHeight(context.Context) (uint64, error)
	GetReceiptsByBlockNumber(context.Context, uint64) ([]*model.Receipt, error)
	AddTransactionToAddressIndex(context.Context, common.Address, common.Hash) error
	GetTransactionsByAddress(context.Context, common.Address, port.Page) ([]common.Hash, string, error)
}

// seedStatistics writes the same random chain for the same seed: heights 0
// to latest with gaps, random senders, targets, values, miners and receipt
// fields, some receipts missing, and Transfer logs. statisticsAccounts[0]
// sends or receives every transaction.
func seedStatistics(t *testing.T, s statisticsStore, seed uint64, latest uint64, perBlock int, gaps bool) {
	t.Helper()
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(seed, seed))
	account := func() common.Address { return statisticsAccounts[rng.IntN(len(statisticsAccounts))] }
	index := []common.Hash{}
	for h := uint64(0); h <= latest; h++ {
		if gaps && h != latest && rng.IntN(9) == 0 {
			continue
		}
		b := &model.Block{Number: h, Time: 1000 + 2*h, Miner: account(), GasLimit: 30_000_000,
			GasUsed: uint64(rng.IntN(1_000_000)), Hash: crypto.Keccak256Hash([]byte{'b', byte(h), byte(h >> 8)})}
		n := perBlock
		if gaps {
			n = rng.IntN(perBlock + 1)
		}
		for i := 0; i < n; i++ {
			from, to := account(), account()
			if rng.IntN(2) == 0 {
				from = statisticsAccounts[0]
			} else {
				to = statisticsAccounts[0]
			}
			tx := &model.Transaction{
				Hash: crypto.Keccak256Hash([]byte{'t', byte(h), byte(h >> 8), byte(i)}), From: from, To: &to,
				Value: big.NewInt(rng.Int64N(1000)), GasPrice: big.NewInt(rng.Int64N(50)), BlockHash: b.Hash, BlockNumber: h, Index: uint(i),
				Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
			}
			if gaps && rng.IntN(8) == 0 {
				tx.To = nil
			}
			if rng.IntN(3) == 0 {
				tx.Input = []byte{1}
			}
			b.Transactions = append(b.Transactions, tx)
		}
		require.NoError(t, s.SetBlock(ctx, b))
		for i, tx := range b.Transactions {
			index = append(index, tx.Hash)
			if gaps && rng.IntN(12) == 0 {
				continue // a transaction without a receipt
			}
			r := &model.Receipt{TxHash: tx.Hash, TxIndex: uint(i), BlockHash: b.Hash, BlockNumber: h,
				Status: uint64(rng.IntN(2)), GasUsed: uint64(21000 + rng.IntN(1000)), Logs: []*model.Log{}}
			r.CumulativeGasUsed = r.GasUsed
			if rng.IntN(2) == 0 {
				r.EffectiveGasPrice = big.NewInt(rng.Int64N(100))
			}
			if rng.IntN(3) == 0 {
				r.Logs = []*model.Log{{
					Address: common.Address{0x70 + byte(rng.IntN(2))},
					Topics: []common.Hash{common.HexToHash(port.ERC20TransferTopic),
						common.BytesToHash(account().Bytes()), common.BytesToHash(account().Bytes())},
					Data:        common.BigToHash(big.NewInt(rng.Int64N(1000))).Bytes(),
					BlockNumber: h, BlockHash: b.Hash, TxHash: tx.Hash, TxIndex: uint(i),
				}}
			}
			require.NoError(t, s.SetReceipt(ctx, r))
		}
	}
	for _, hash := range index {
		require.NoError(t, s.AddTransactionToAddressIndex(ctx, statisticsAccounts[0], hash))
	}
	require.NoError(t, s.SetLatestHeight(ctx, latest))
}

// TestStatisticsReadsUseBatches: the statistics read blocks and receipts 64
// heights at a time, and an address's transactions, receipts and block times
// 256 entries at a time.
func TestStatisticsReadsUseBatches(t *testing.T) {
	const latest, perBlock = 149, 4 // 150 heights and 600 transactions
	ctx := context.Background()
	seed := newTestStore(t)
	seedStatistics(t, seed, 1, latest, perBlock, false)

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

	addr := statisticsAccounts[0]
	for _, c := range []struct {
		name string
		want int64
		read func() error
	}{
		// three groups of blocks and receipts
		{"gas by range", 6, func() error { _, err := s.GetGasStatsByBlockRange(ctx, 0, latest); return err }},
		{"gas by address", 6, func() error { _, err := s.GetGasStatsByAddress(ctx, addr, 0, latest); return err }},
		{"top by gas", 6, func() error { _, err := s.GetTopAddressesByGasUsed(ctx, 10, 0, latest); return err }},
		{"top by count", 6, func() error { _, err := s.GetTopAddressesByTxCount(ctx, 10, 0, latest); return err }},
		// and the latest height
		{"top miners", 7, func() error { _, err := s.GetTopMiners(ctx, 10, 0, 0); return err }},
		// the latest height, three groups of receipts, and no token to describe
		{"token balances", 4, func() error {
			_, err := s.GetTokenBalances(ctx, common.Address{0xee}, "")
			return err
		}},
		{"network metrics", 1, func() error { _, err := s.GetNetworkMetrics(ctx, 0, 1<<40); return err }},
		// three groups of list entries, transactions, receipts and block times
		{"address", 12, func() error { _, err := s.GetAddressStats(ctx, addr); return err }},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := tracer.all.Load()
			require.NoError(t, c.read())
			t.Logf("statements: %d", tracer.all.Load()-before)
			assert.Equal(t, c.want, tracer.all.Load()-before)
		})
	}
}

// TestReceiptRange: a range answers what its heights answer alone, and one
// that is too long or reversed is refused.
func TestReceiptRange(t *testing.T) {
	const latest = 99
	ctx := context.Background()
	s := newTestStore(t)
	seedStatistics(t, s, 3, latest, 4, true)

	from, to := uint64(20), 20+history.MaxReceiptRange-1
	got, err := s.GetReceiptsByBlockRange(ctx, from, to)
	require.NoError(t, err)
	want := map[uint64][]*model.Receipt{}
	for h := from; h <= to; h++ {
		receipts, err := s.GetReceiptsByBlockNumber(ctx, h)
		require.NoError(t, err)
		if len(receipts) > 0 {
			want[h] = receipts
		}
	}
	require.NotEmpty(t, want)
	require.Equal(t, want, got)

	for _, r := range [][2]uint64{{from, to + 1}, {5, 4}, {0, 1 << 63}} {
		_, err := s.GetReceiptsByBlockRange(ctx, r[0], r[1])
		require.ErrorIs(t, err, port.ErrBatchTooLarge, "%v", r)
	}
}

// TestStatisticsAcrossInt64: heights are stored as int64, so a range across
// its largest value still finds the blocks below it.
func TestStatisticsAcrossInt64(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	const height = uint64(1<<63 - 2)
	require.NoError(t, s.SetBlock(ctx, &model.Block{Number: height, Hash: common.Hash{1}, GasLimit: 10}))
	stats, err := s.GetGasStatsByBlockRange(ctx, height-10, height+10)
	require.NoError(t, err)
	require.Equal(t, uint64(1), stats.BlockCount)
}

// singleRecords hides every batch read of a store but those history.Source
// requires, and fails the transaction batches, so the statistics read one
// record at a time: the baseline the batched results are compared with.
type singleRecords struct{ history.Source }

func (s singleRecords) GetTransactions(context.Context, []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	return nil, nil, errors.New("no batch")
}

func (s singleRecords) GetReceipts(context.Context, []common.Hash) ([]*model.Receipt, error) {
	return nil, errors.New("no batch")
}

// statistics reads every statistic of a store, either through the store
// (batched) or one record at a time; lists are ordered by address, since
// ties have no order.
func statistics(t *testing.T, s statisticsStore, single bool) map[string]any {
	t.Helper()
	ctx := context.Background()
	out := map[string]any{}
	put := func(name string, v any, err error) {
		if err != nil {
			// Store errors name the driver; only whether it failed is compared.
			out[name] = "error"
			return
		}
		out[name] = v
	}
	base := singleRecords{s}
	latest, err := s.GetLatestHeight(ctx)
	require.NoError(t, err)
	for _, r := range [][2]uint64{{0, latest}, {5, 70}, {63, 64}, {0, latest + 200}} {
		key := func(name string, addr common.Address) string {
			return strings.Join([]string{name, addr.Hex(), big.NewInt(int64(r[0])).String(), big.NewInt(int64(r[1])).String()}, " ")
		}
		var (
			gas    *port.GasStats
			byGas  []port.AddressGasStats
			byTx   []port.AddressActivityStats
			miners []port.MinerStats
		)
		if single {
			gas, err = history.GasStatsByBlockRange(ctx, base, r[0], r[1])
			put(key("gas", common.Address{}), gas, err)
			byGas, err = history.TopAddressesByGasUsed(ctx, base, 100, r[0], r[1])
		} else {
			gas, err = s.GetGasStatsByBlockRange(ctx, r[0], r[1])
			put(key("gas", common.Address{}), gas, err)
			byGas, err = s.GetTopAddressesByGasUsed(ctx, 100, r[0], r[1])
		}
		slices.SortFunc(byGas, func(a, b port.AddressGasStats) int { return a.Address.Cmp(b.Address) })
		put(key("topGas", common.Address{}), byGas, err)
		if single {
			byTx, err = history.TopAddressesByTxCount(ctx, base, 100, r[0], r[1])
		} else {
			byTx, err = s.GetTopAddressesByTxCount(ctx, 100, r[0], r[1])
		}
		slices.SortFunc(byTx, func(a, b port.AddressActivityStats) int { return a.Address.Cmp(b.Address) })
		put(key("topTx", common.Address{}), byTx, err)
		if single {
			miners, err = history.TopMiners(ctx, base, 100, r[0], r[1])
		} else {
			miners, err = s.GetTopMiners(ctx, 100, r[0], r[1])
		}
		slices.SortFunc(miners, func(a, b port.MinerStats) int { return a.Address.Cmp(b.Address) })
		put(key("miners", common.Address{}), miners, err)
		for _, addr := range statisticsAccounts {
			var a *port.AddressGasStats
			if single {
				a, err = history.GasStatsByAddress(ctx, base, addr, r[0], r[1])
			} else {
				a, err = s.GetGasStatsByAddress(ctx, addr, r[0], r[1])
			}
			put(key("gasOf", addr), a, err)
		}
	}
	for _, addr := range statisticsAccounts {
		var (
			balances []port.TokenBalance
			stats    *port.AddressStats
		)
		if single {
			balances, err = history.TokenBalances(ctx, base, addr, "", history.NativeCoin{}, nil)
		} else {
			balances, err = s.GetTokenBalances(ctx, addr, "")
		}
		for i := range balances {
			balances[i] = port.TokenBalance{ContractAddress: balances[i].ContractAddress, Balance: balances[i].Balance}
		}
		slices.SortFunc(balances, func(a, b port.TokenBalance) int { return a.ContractAddress.Cmp(b.ContractAddress) })
		put("tokens "+addr.Hex(), balances, err)
		if single {
			stats, err = history.AddressStats(ctx, base, addr, func(yield func(common.Hash) error) error {
				page := port.FirstPage(100)
				for {
					hashes, next, err := s.GetTransactionsByAddress(ctx, addr, page)
					if err != nil {
						return err
					}
					for _, h := range hashes {
						if err := yield(h); err != nil {
							return err
						}
					}
					if next == "" {
						return nil
					}
					page.After = next
				}
			})
		} else {
			stats, err = s.GetAddressStats(ctx, addr)
		}
		put("address "+addr.Hex(), stats, err)
	}
	return out
}

// TestBatchedStatisticsMatchSingleReads: over random data, on both drivers,
// the statistics are those reading one record at a time gives, also with
// damaged and missing records.
func TestBatchedStatisticsMatchSingleReads(t *testing.T) {
	const latest = 299
	for _, seed := range []uint64{2, 3} {
		pg := newTestStore(t)
		seedStatistics(t, pg, seed, latest, 5, true)
		pebble, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, pebble.Close()) })
		seedStatistics(t, pebble, seed, latest, 5, true)

		want := statistics(t, pg, true)
		require.Equal(t, want, statistics(t, pg, false), "postgres, seed %d", seed)
		require.Equal(t, statistics(t, pebble, true), statistics(t, pebble, false), "pebble, seed %d", seed)
		require.Equal(t, want, statistics(t, pebble, false), "pebble against postgres, seed %d", seed)

		for name, damage := range map[string]string{
			"an unreadable block":       "UPDATE blocks SET data = '\\x00' WHERE number = 7",
			"an unreadable receipt":     "UPDATE receipts SET data = '\\x00' WHERE tx_hash = (SELECT hash FROM transactions WHERE block_number > 70 ORDER BY block_number, tx_index LIMIT 1)",
			"an unreadable transaction": "UPDATE transactions SET data = '\\x00' WHERE hash = (SELECT hash FROM transactions WHERE block_number > 140 ORDER BY block_number, tx_index LIMIT 1)",
			"a missing transaction row": "DELETE FROM transactions WHERE hash = (SELECT hash FROM transactions WHERE block_number > 200 ORDER BY block_number, tx_index LIMIT 1)",
		} {
			tag, err := pg.pool.Exec(context.Background(), damage)
			require.NoError(t, err, name)
			require.EqualValues(t, 1, tag.RowsAffected(), name)
			got := statistics(t, pg, false)
			baseline := statistics(t, pg, true)
			if name == "an unreadable block" {
				// The time of a block is read from its column, as the address
				// list's block times are, so the damaged block still has one.
				for k := range baseline {
					if strings.HasPrefix(k, "address ") {
						delete(baseline, k)
						delete(got, k)
					}
				}
			}
			require.Equal(t, baseline, got, "%s, seed %d", name, seed)
		}
	}
}
