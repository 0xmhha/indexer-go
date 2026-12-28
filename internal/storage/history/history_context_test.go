package history

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const headHeight = 9

// endingSource ends the context while it reads the receipts of block last, and
// counts the blocks whose receipts were read.
type endingSource struct {
	port.BlockReader
	last uint64
	end  context.CancelFunc
	read int
	late int // reads after the end
}

func (s *endingSource) GetLatestHeight(context.Context) (uint64, error) { return headHeight, nil }

func (s *endingSource) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if err := ctx.Err(); err != nil {
		s.late++
		return nil, err
	}
	return &model.Block{Number: height, Transactions: []*model.Transaction{{}}}, nil
}

func (s *endingSource) GetReceipt(ctx context.Context, _ common.Hash) (*model.Receipt, error) {
	s.read++
	if s.read == int(s.last)+1 {
		s.end()
	}
	return nil, port.ErrNotFound
}

func (s *endingSource) GetReceiptsByBlockNumber(ctx context.Context, height uint64) ([]*model.Receipt, error) {
	s.read++
	if height == s.last {
		s.end()
		return nil, ctx.Err()
	}
	return []*model.Receipt{{}}, nil
}

// TestStatisticsOfAnEndedContext: a statistic whose context ends while a block
// is read reads no further block and is an error, also at the last block.
func TestStatisticsOfAnEndedContext(t *testing.T) {
	for name, statistic := range map[string]func(context.Context, Source) error{
		"gas by range": func(ctx context.Context, s Source) error {
			_, err := GasStatsByBlockRange(ctx, s, 0, headHeight)
			return err
		},
		"gas by address": func(ctx context.Context, s Source) error {
			_, err := GasStatsByAddress(ctx, s, common.Address{}, 0, headHeight)
			return err
		},
		"top by gas": func(ctx context.Context, s Source) error {
			_, err := TopAddressesByGasUsed(ctx, s, 1, 0, headHeight)
			return err
		},
		"top by count": func(ctx context.Context, s Source) error {
			_, err := TopAddressesByTxCount(ctx, s, 1, 0, headHeight)
			return err
		},
		"top miners": func(ctx context.Context, s Source) error {
			_, err := TopMiners(ctx, s, 1, 0, headHeight)
			return err
		},
		"token balances": func(ctx context.Context, s Source) error {
			_, err := TokenBalances(ctx, s, common.Address{}, "", NativeCoin{}, nil)
			return err
		},
	} {
		for _, last := range []uint64{3, headHeight} {
			ctx, cancel := context.WithCancel(t.Context())
			s := &endingSource{last: last, end: cancel}
			require.ErrorIs(t, statistic(ctx, s), context.Canceled, "%s, ended at %d", name, last)
			require.Equal(t, int(last)+1, s.read, "%s, ended at %d", name, last)
			require.Zero(t, s.late, "%s, ended at %d", name, last)
		}
	}
}
