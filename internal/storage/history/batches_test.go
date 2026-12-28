package history

import (
	"context"
	"errors"
	"math"
	"math/big"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

var errUnreadable = errors.New("unreadable")

// chainSource is a chain of one transaction per block, from height base on,
// with records that can be missing or unreadable.
type chainSource struct {
	port.BlockReader
	base, latest       uint64
	noBlock, badBlock  map[uint64]bool
	badReceipts        map[uint64]bool
	noBlocks, noRanges bool        // the group reads fail
	ranges             int         // successful and failed receipt range reads
	spans              [][2]uint64 // the heights of each of them
	singles            int         // blocks and receipts read one height at a time
	end                context.CancelFunc
	endAt              int // the receipt range read that ends the context
}

func (s *chainSource) has(h uint64) bool { return h >= s.base && h <= s.latest && !s.noBlock[h] }

func (s *chainSource) block(h uint64) (*model.Block, error) {
	switch {
	case !s.has(h):
		return nil, port.ErrNotFound
	case s.badBlock[h]:
		return nil, errUnreadable
	}
	return &model.Block{Number: h, Time: 10 * (h - s.base), GasLimit: 100, GasUsed: h - s.base,
		Miner:        common.Address{byte(h % 3)},
		Transactions: []*model.Transaction{{From: common.Address{byte(h % 2)}, GasPrice: big.NewInt(int64(h % 7))}}}, nil
}

func (s *chainSource) receipts(h uint64) ([]*model.Receipt, error) {
	switch {
	case !s.has(h):
		return []*model.Receipt{}, nil
	case s.badReceipts[h]:
		return nil, errUnreadable
	}
	return []*model.Receipt{{GasUsed: 1 + h%5}}, nil
}

func (s *chainSource) GetLatestHeight(context.Context) (uint64, error) { return s.latest, nil }

func (s *chainSource) GetBlock(_ context.Context, h uint64) (*model.Block, error) {
	s.singles++
	return s.block(h)
}

func (s *chainSource) GetReceiptsByBlockNumber(_ context.Context, h uint64) ([]*model.Receipt, error) {
	s.singles++
	return s.receipts(h)
}

func (s *chainSource) GetBlocks(_ context.Context, start, end uint64) ([]*model.Block, error) {
	if s.noBlocks {
		return nil, errUnreadable
	}
	var out []*model.Block
	for h := start; ; h++ {
		b, err := s.block(h)
		if err == nil {
			out = append(out, b)
		} else if !errors.Is(err, port.ErrNotFound) {
			return nil, err
		}
		if h == end {
			return out, nil
		}
	}
}

// rangeSource is a chainSource that reads receipts by range.
type rangeSource struct{ *chainSource }

func (s rangeSource) GetReceiptsByBlockRange(ctx context.Context, from, to uint64) (map[uint64][]*model.Receipt, error) {
	s.ranges++
	s.spans = append(s.spans, [2]uint64{from, to})
	if s.end != nil && s.ranges == s.endAt {
		s.end()
		return nil, ctx.Err()
	}
	if s.noRanges {
		return nil, errUnreadable
	}
	out := map[uint64][]*model.Receipt{}
	for h := from; ; h++ {
		rs, err := s.receipts(h)
		if err != nil {
			return nil, err
		}
		if len(rs) > 0 {
			out[h] = rs
		}
		if h == to {
			return out, nil
		}
	}
}

// blockStatistics are the statistics that read blocks by height.
func blockStatistics(ctx context.Context, t *testing.T, s Source, from, to uint64) []any {
	t.Helper()
	gas, err := GasStatsByBlockRange(ctx, s, from, to)
	require.NoError(t, err)
	byAddress, err := GasStatsByAddress(ctx, s, common.Address{1}, from, to)
	require.NoError(t, err)
	byGas, err := TopAddressesByGasUsed(ctx, s, 100, from, to)
	require.NoError(t, err)
	// Ties have no order.
	slices.SortFunc(byGas, func(a, b port.AddressGasStats) int { return a.Address.Cmp(b.Address) })
	byCount, err := TopAddressesByTxCount(ctx, s, 100, from, to)
	require.NoError(t, err)
	slices.SortFunc(byCount, func(a, b port.AddressActivityStats) int { return a.Address.Cmp(b.Address) })
	miners, err := TopMiners(ctx, s, 10, from, to)
	require.NoError(t, err)
	byMiner := map[common.Address]port.MinerStats{}
	for _, m := range miners {
		byMiner[m.Address] = m
	}
	return []any{gas, byAddress, byGas, byCount, byMiner}
}

// TestStatisticsOfGroups: reading in groups answers what reading one height
// at a time does, with missing and unreadable records, failing group reads
// and ranges that end at the largest height.
func TestStatisticsOfGroups(t *testing.T) {
	for name, c := range map[string]struct {
		source chainSource
		from   uint64
		to     uint64
	}{
		"whole groups":        {source: chainSource{latest: 127}, to: 127},
		"past the head":       {source: chainSource{latest: 100}, from: 3, to: 400},
		"missing blocks":      {source: chainSource{latest: 200, noBlock: map[uint64]bool{0: true, 63: true, 64: true}}, to: 200},
		"no block in a group": {source: chainSource{base: 130, latest: 140}, to: 140},
		"unreadable": {source: chainSource{latest: 200,
			badBlock: map[uint64]bool{5: true, 190: true}, badReceipts: map[uint64]bool{70: true, 128: true}}, to: 200},
		"failing block reads":   {source: chainSource{latest: 200, noBlocks: true}, to: 200},
		"failing receipt reads": {source: chainSource{latest: 200, noRanges: true}, to: 200},
		"across the largest int64": {source: chainSource{base: math.MaxInt64 - 100, latest: math.MaxInt64 + 100},
			from: math.MaxInt64 - 100, to: math.MaxInt64 + 100},
		"largest heights": {source: chainSource{base: math.MaxUint64 - 100, latest: math.MaxUint64},
			from: math.MaxUint64 - 100, to: math.MaxUint64},
	} {
		t.Run(name, func(t *testing.T) {
			single, grouped := c.source, c.source
			want := blockStatistics(t.Context(), t, &single, c.from, c.to)
			require.Equal(t, want, blockStatistics(t.Context(), t, rangeSource{&grouped}, c.from, c.to))
			if name != "largest heights" {
				require.NotZero(t, grouped.ranges)
			}
			if name == "whole groups" {
				require.Zero(t, grouped.singles)
			}
			for _, span := range grouped.spans {
				require.LessOrEqual(t, span[1], uint64(math.MaxInt64), "a store may keep heights as int64")
			}
		})
	}
}

// TestEachHeightOnce: every height is visited once and in order, in groups of
// at most blockGroup heights that follow each other.
func TestEachHeightOnce(t *testing.T) {
	const from = 10
	for _, heights := range []uint64{1, blockGroup - 1, blockGroup, blockGroup + 1, 3 * blockGroup, 3*blockGroup + 5} {
		s := &chainSource{latest: 1000}
		to := from + heights - 1
		var visited, want []uint64
		require.NoError(t, eachHeight(t.Context(), rangeSource{s}, from, to, true, func(g *heightGroup, height uint64) {
			visited = append(visited, height)
			b, err := g.block(t.Context(), height)
			require.NoError(t, err)
			require.Equal(t, height, b.Number)
		}))
		var spans [][2]uint64
		for h := uint64(from); h <= to; h++ {
			want = append(want, h)
			if (h-from)%blockGroup == 0 {
				spans = append(spans, [2]uint64{h, min(h+blockGroup-1, to)})
			}
		}
		require.Equal(t, want, visited)
		require.Equal(t, spans, s.spans)

		stats, err := GasStatsByBlockRange(t.Context(), rangeSource{s}, from, to)
		require.NoError(t, err)
		require.Equal(t, heights, stats.BlockCount)
		require.Equal(t, heights, stats.TransactionCount)
	}
}

// TestHeightGroupReads: a group without blocks asks for no receipts, and the
// receipts of a height outside a group are read alone.
func TestHeightGroupReads(t *testing.T) {
	s := &chainSource{base: 100, latest: 200}
	require.NotNil(t, readHeightGroup(t.Context(), rangeSource{s}, 0, 63, true).blocks)
	require.Empty(t, s.spans)

	g := readHeightGroup(t.Context(), rangeSource{s}, 100, 110, true)
	receipts, err := g.receiptsOf(t.Context(), 111)
	require.NoError(t, err)
	require.Len(t, receipts, 1)
	require.Equal(t, 1, s.singles)
}

// TestStatisticsEndBetweenGroups: a context that ends while a group is read
// is an error and nothing more is read.
func TestStatisticsEndBetweenGroups(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := &chainSource{latest: 300, end: cancel, endAt: 2}
	_, err := GasStatsByBlockRange(ctx, rangeSource{s}, 0, 300)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 2, s.ranges)
	require.Zero(t, s.singles)

	ctx, cancel = context.WithCancel(t.Context())
	s = &chainSource{latest: 300, end: cancel, endAt: 2}
	_, err = TokenBalances(ctx, rangeSource{s}, common.Address{}, "", NativeCoin{}, nil)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 2, s.ranges)
	require.Zero(t, s.singles)
}

// listSource holds the transactions of an address list, one block each.
type listSource struct {
	port.BlockReader
	hashes                   []common.Hash
	noTx, noReceipt          map[common.Hash]bool
	failBatches, failTimes   bool
	batches, timeReads, ones int
	end                      context.CancelFunc
}

func (s *listSource) index(h common.Hash) uint64 { return uint64(h.Big().Int64()) }

func (s *listSource) GetTransaction(_ context.Context, h common.Hash) (*model.Transaction, *port.TxLocation, error) {
	s.ones++
	if s.noTx[h] {
		return nil, nil, errUnreadable
	}
	return &model.Transaction{Hash: h, To: &common.Address{}, Value: big.NewInt(1)},
		&port.TxLocation{BlockHeight: s.index(h)}, nil
}

func (s *listSource) GetReceipt(_ context.Context, h common.Hash) (*model.Receipt, error) {
	s.ones++
	if s.noReceipt[h] {
		return nil, errUnreadable
	}
	return &model.Receipt{Status: 1, GasUsed: 2}, nil
}

func (s *listSource) GetBlock(_ context.Context, h uint64) (*model.Block, error) {
	s.ones++
	return &model.Block{Number: h, Time: 1000 + h}, nil
}

func (s *listSource) GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	s.batches++
	if s.end != nil {
		s.end()
		return nil, nil, ctx.Err()
	}
	if s.failBatches {
		return nil, nil, errUnreadable
	}
	txs := make([]*model.Transaction, len(hashes))
	locations := make([]*port.TxLocation, len(hashes))
	var first error
	for i, h := range hashes {
		var err error
		ones := s.ones
		txs[i], locations[i], err = s.GetTransaction(ctx, h)
		s.ones = ones
		if first == nil {
			first = err
		}
	}
	return txs, locations, first
}

func (s *listSource) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	if s.failBatches {
		return nil, errUnreadable
	}
	out := make([]*model.Receipt, len(hashes))
	var first error
	for i, h := range hashes {
		ones := s.ones
		r, err := s.GetReceipt(ctx, h)
		s.ones = ones
		out[i] = r
		if first == nil {
			first = err
		}
	}
	return out, first
}

// timedSource is a listSource that reads block times in one go.
type timedSource struct{ *listSource }

func (s timedSource) GetBlockTimes(_ context.Context, heights []uint64) (map[uint64]uint64, error) {
	s.timeReads++
	if s.failTimes {
		return nil, errUnreadable
	}
	out := map[uint64]uint64{}
	for _, h := range heights {
		out[h] = 1000 + h
	}
	return out, nil
}

func (s *listSource) each(yield func(common.Hash) error) error {
	for _, h := range s.hashes {
		if err := yield(h); err != nil {
			return err
		}
	}
	return nil
}

// TestAddressStatsGroups: an address's statistics read its list in groups and
// are the same with failing batches and without port.BlockTimeReader;
// unreadable records are left out.
func TestAddressStatsGroups(t *testing.T) {
	const n = 2*maxAddressGroup + 10
	base := listSource{noTx: map[common.Hash]bool{}, noReceipt: map[common.Hash]bool{}}
	for i := 1; i <= n; i++ {
		base.hashes = append(base.hashes, common.BigToHash(big.NewInt(int64(i))))
	}
	base.noTx[base.hashes[0]] = true
	base.noReceipt[base.hashes[n-1]] = true
	want := &port.AddressStats{
		TotalTransactions: n - 1, SentCount: n - 1, ReceivedCount: n - 1, SuccessCount: n - 2,
		TotalGasUsed: 2 * (n - 2), TotalGasCost: new(big.Int),
		TotalValueSent: big.NewInt(n - 2), TotalValueReceived: big.NewInt(n - 2),
		UniqueAddressCount: 1, FirstTransactionTimestamp: 1002, LastTransactionTimestamp: 1000 + n,
	}

	grouped := base
	got, err := AddressStats(t.Context(), timedSource{&grouped}, common.Address{}, grouped.each)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.Equal(t, 3, grouped.batches)
	require.Equal(t, 3, grouped.timeReads)
	require.Equal(t, 2, grouped.ones, "only the two records the batches left out")

	for name, s := range map[string]listSource{"failing batches": func() listSource {
		s := base
		s.failBatches = true
		return s
	}(), "failing times": func() listSource {
		s := base
		s.failTimes = true
		return s
	}()} {
		got, err := AddressStats(t.Context(), timedSource{&s}, common.Address{}, s.each)
		require.NoError(t, err, name)
		require.Equal(t, want, got, name)
	}
	plain := base
	got, err = AddressStats(t.Context(), &plain, common.Address{}, plain.each)
	require.NoError(t, err)
	require.Equal(t, want, got, "without block times")

	ctx, cancel := context.WithCancel(t.Context())
	ended := base
	ended.end = cancel
	_, err = AddressStats(ctx, &ended, common.Address{}, ended.each)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, ended.batches, "no further group")
	require.Zero(t, ended.ones)
}
