package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/mcp"
)

// extraPreview is the bytes of a header's extra data an answer shows.
const extraPreview = 64

// TransactionSummary is one transaction of a block.
type TransactionSummary struct {
	Index    int             `json:"index"`
	Hash     common.Hash     `json:"hash"`
	Type     uint8           `json:"type"`
	From     common.Address  `json:"from"`
	To       *common.Address `json:"to,omitempty"`
	Value    ai.Amount       `json:"value,omitempty"`
	Selector ai.Code         `json:"method_selector,omitempty"`
}

// TransactionsState says why a block has no transactions to show.
type TransactionsState string

// TransactionsNotCollected is a block stored without its transactions: it
// used gas, so it has some. A database of declared data holds such blocks.
const TransactionsNotCollected TransactionsState = "not_collected"

// Block is a block header and its transactions. Without TxCount nothing is
// known about them.
type Block struct {
	Number       uint64               `json:"number"`
	Hash         common.Hash          `json:"hash"`
	ParentHash   common.Hash          `json:"parent_hash"`
	Miner        common.Address       `json:"miner"`
	Time         uint64               `json:"time"`
	GasUsed      uint64               `json:"gas_used"`
	GasLimit     uint64               `json:"gas_limit"`
	Size         uint64               `json:"size,omitempty"`
	BaseFee      ai.Amount            `json:"base_fee,omitempty"`
	Extra        Blob                 `json:"extra"`
	TxCount      *int                 `json:"tx_count,omitempty"`
	State        TransactionsState    `json:"transactions_state,omitempty"`
	Transactions []TransactionSummary `json:"transactions,omitempty"`
	Omitted      int                  `json:"omitted_transactions,omitempty"`
}

// BlockAnswer is a block, absent when it is not indexed.
type BlockAnswer struct {
	Head
	Block *Block `json:"block,omitempty"`
}

type blockArguments struct {
	Number *uint64 `json:"number"`
	Hash   *string `json:"hash"`
}

// blockAt is the block of a height, nil when the store has none.
func (s *set) blockAt(ctx context.Context, height uint64) (*model.Block, error) {
	return s.oneBlock(ctx, func(ctx context.Context) (*model.Block, error) { return s.store.GetBlock(ctx, height) })
}

func (s *set) oneBlock(ctx context.Context, get func(context.Context) (*model.Block, error)) (*model.Block, error) {
	var block *model.Block
	err := s.query(ctx, func(ctx context.Context) (err error) {
		block, err = get(ctx)
		return err
	})
	switch {
	case errors.Is(err, port.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read the block: %w", err)
	}
	return block, nil
}

func (s *set) block(ctx context.Context, args blockArguments) (BlockAnswer, error) {
	var out BlockAnswer
	err := s.read(ctx, func(ctx context.Context, v view) error {
		out = BlockAnswer{Head: v.head}
		if !v.indexed {
			return nil
		}
		var block *model.Block
		var err error
		switch {
		case args.Hash != nil:
			block, err = s.oneBlock(ctx, func(ctx context.Context) (*model.Block, error) {
				return s.store.GetBlockByHash(ctx, common.HexToHash(*args.Hash))
			})
		case args.Number != nil:
			if *args.Number <= v.head.Height {
				block, err = s.blockAt(ctx, *args.Number)
			}
		default:
			block, err = s.blockAt(ctx, v.head.Height)
		}
		// Without a snapshot a later block can be there already.
		if err != nil || block == nil || block.Number > v.head.Height {
			return err
		}
		summaries := make([]TransactionSummary, 0, min(len(block.Transactions), maxListed))
		for i, tx := range block.Transactions[:cap(summaries)] {
			summaries = append(summaries, TransactionSummary{Index: i, Hash: tx.Hash, Type: tx.Type, From: tx.From,
				To: tx.To, Value: amount(tx.Value), Selector: selector(tx)})
		}
		header := Block{Number: block.Number, Hash: block.Hash, ParentHash: block.ParentHash, Miner: block.Miner,
			Time: block.Time, GasUsed: block.GasUsed, GasLimit: block.GasLimit, Size: block.Size,
			BaseFee: amount(block.BaseFee), Extra: blob(block.Extra, extraPreview)}
		if count := len(block.Transactions); count > 0 || block.GasUsed == 0 {
			header.TxCount = &count
		} else {
			header.State = TransactionsNotCollected
		}
		out.Found = true
		head := out.Head
		out, err = fit(s, len(summaries), func(k int) BlockAnswer {
			cut := header
			cut.Transactions, cut.Omitted = summaries[:k], len(block.Transactions)-k
			return BlockAnswer{Head: head, Block: &cut}
		})
		return err
	})
	return out, err
}

func (s *set) blockTool() mcp.Tool {
	return tool{
		spec: mcp.ToolSpec{Name: "indexer_get_block", Title: "Block",
			Description: "One indexed block by number or hash, the latest without either, with a summary of its transactions.",
			Input: object(map[string]*mcp.Schema{
				"number": blockSchema("Block number. Not with hash."),
				"hash":   hashSchema("Block hash. Not with number."),
			})},
		run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			args, err := decode[blockArguments](raw)
			if err != nil {
				return nil, err
			}
			if args.Number != nil && args.Hash != nil {
				return nil, mcp.Invalid("invalid arguments: give number or hash, not both")
			}
			return s.block(ctx, args)
		},
	}
}
