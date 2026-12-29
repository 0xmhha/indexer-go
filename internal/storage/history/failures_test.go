package history

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

var errStore = &port.StoreError{Cause: errors.New("store failed")}

// failingSource is a chainSource whose block or receipt reads fail at some
// heights.
type failingSource struct {
	*chainSource
	blockErr, receiptErr map[uint64]error
}

func (s failingSource) GetBlock(ctx context.Context, h uint64) (*model.Block, error) {
	if err := s.blockErr[h]; err != nil {
		return nil, err
	}
	return s.chainSource.GetBlock(ctx, h)
}

func (s failingSource) GetReceiptsByBlockNumber(ctx context.Context, h uint64) ([]*model.Receipt, error) {
	if err := s.receiptErr[h]; err != nil {
		return nil, err
	}
	return s.chainSource.GetReceiptsByBlockNumber(ctx, h)
}

// blockStatisticCalls are the statistics that read blocks or receipts by
// height.
var blockStatisticCalls = map[string]struct {
	readsBlocks bool
	call        func(context.Context, Source) error
}{
	"gas by range": {true, func(ctx context.Context, s Source) error {
		_, err := GasStatsByBlockRange(ctx, s, 0, headHeight)
		return err
	}},
	"gas by address": {true, func(ctx context.Context, s Source) error {
		_, err := GasStatsByAddress(ctx, s, common.Address{}, 0, headHeight)
		return err
	}},
	"top by gas": {true, func(ctx context.Context, s Source) error {
		_, err := TopAddressesByGasUsed(ctx, s, 1, 0, headHeight)
		return err
	}},
	"top by count": {true, func(ctx context.Context, s Source) error {
		_, err := TopAddressesByTxCount(ctx, s, 1, 0, headHeight)
		return err
	}},
	"top miners": {true, func(ctx context.Context, s Source) error {
		_, err := TopMiners(ctx, s, 1, 0, headHeight)
		return err
	}},
	"token balances": {false, func(ctx context.Context, s Source) error {
		_, err := TokenBalances(ctx, s, common.Address{}, "", NativeCoin{}, nil)
		return err
	}},
}

// TestStatisticsOfFailedReads: a read that fails fails the statistic; a
// record that is not stored or does not decode is left out.
func TestStatisticsOfFailedReads(t *testing.T) {
	for name, c := range blockStatisticCalls {
		for kind, failure := range map[string]error{"store failure": errStore, "context": context.DeadlineExceeded} {
			source := func() *chainSource { return &chainSource{latest: headHeight} }
			err := c.call(t.Context(), failingSource{chainSource: source(), receiptErr: map[uint64]error{4: failure}})
			require.ErrorIs(t, err, failure, "%s, receipts, %s", name, kind)
			if c.readsBlocks {
				err = c.call(t.Context(), failingSource{chainSource: source(), blockErr: map[uint64]error{4: failure}})
				require.ErrorIs(t, err, failure, "%s, block, %s", name, kind)
			}
		}
		for kind, leftOut := range map[string]error{"not found": port.ErrNotFound, "damaged": &model.DecodeError{Err: errors.New("damaged")}} {
			s := failingSource{chainSource: &chainSource{latest: headHeight},
				blockErr: map[uint64]error{3: leftOut}, receiptErr: map[uint64]error{4: leftOut}}
			require.NoError(t, c.call(t.Context(), s), "%s, %s", name, kind)
		}
	}
}

// failingList is a listSource whose batches fail and whose single reads of one
// kind fail too.
type failingList struct {
	*listSource
	tx, receipt, block error
}

func (s failingList) GetTransaction(ctx context.Context, h common.Hash) (*model.Transaction, *port.TxLocation, error) {
	if s.tx != nil {
		return nil, nil, s.tx
	}
	return s.listSource.GetTransaction(ctx, h)
}

func (s failingList) GetReceipt(ctx context.Context, h common.Hash) (*model.Receipt, error) {
	if s.receipt != nil {
		return nil, s.receipt
	}
	return s.listSource.GetReceipt(ctx, h)
}

func (s failingList) GetBlock(ctx context.Context, h uint64) (*model.Block, error) {
	if s.block != nil {
		return nil, s.block
	}
	return s.listSource.GetBlock(ctx, h)
}

// TestAddressStatsOfFailedReads is TestStatisticsOfFailedReads for an
// address's list.
func TestAddressStatsOfFailedReads(t *testing.T) {
	list := func() *listSource {
		return &listSource{failBatches: true, hashes: []common.Hash{common.BigToHash(big.NewInt(1))}}
	}
	for name, s := range map[string]failingList{
		"transaction": {listSource: list(), tx: errStore},
		"receipt":     {listSource: list(), receipt: errStore},
		"block":       {listSource: list(), block: errStore},
	} {
		_, err := AddressStats(t.Context(), s, common.Address{}, s.each)
		require.ErrorIs(t, err, errStore, name)
	}
	for name, s := range map[string]failingList{
		"transaction": {listSource: list(), tx: port.ErrNotFound},
		"receipt":     {listSource: list(), receipt: port.ErrNotFound},
		"block":       {listSource: list(), block: port.ErrNotFound},
	} {
		_, err := AddressStats(t.Context(), s, common.Address{}, s.each)
		require.NoError(t, err, name)
	}
}

// TestTokenBalancesEndsWhileDescribing: a context that ends while a token is
// described is an error and no further token is described.
func TestTokenBalancesEndsWhileDescribing(t *testing.T) {
	owner := common.Address{1}
	transfer := func(token byte) *model.Log {
		return &model.Log{Address: common.Address{token}, Data: common.LeftPadBytes([]byte{1}, 32),
			Topics: []common.Hash{transferTopic, {}, common.BytesToHash(owner.Bytes())}}
	}
	for _, tokens := range [][]*model.Log{{transfer(2), transfer(3)}, {transfer(2)}} {
		ctx, cancel := context.WithCancel(t.Context())
		described := 0
		_, err := TokenBalances(ctx, &blockSource{receipts: []*model.Receipt{{Logs: tokens}}}, owner, "", NativeCoin{},
			func(context.Context, *port.TokenBalance) {
				described++
				cancel()
			})
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, 1, described)
	}
}
