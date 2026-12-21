package fetch

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/source"
)

// fetchedBlock is one block as the indexing pipeline works on it: the
// chain-neutral model, with hashes, transaction types and chain-specific
// fields exactly as the chain profile decoded them. It is what is stored,
// what features see and what events are built from.
type fetchedBlock struct {
	prepared *feature.PreparedBlock // owned by this block; discarded with its range
	block    *model.Block
	receipts []*model.Receipt
}

func (fb *fetchedBlock) height() uint64 { return fb.block.Number }

// fetchedFromModel wraps a block decoded by a chain profile.
func fetchedFromModel(b *model.Block, rs []*model.Receipt) *fetchedBlock {
	return &fetchedBlock{block: b, receipts: rs}
}

// errNoBlockTransactions is returned when the storage cannot index a block
// in one transaction (port.BlockTransactor).
var errNoBlockTransactions = errors.New("fetch: storage does not support block transactions")

// errNoSource is returned when blocks are read before SetSource.
var errNoSource = errors.New("fetch: no block source (SetSource)")

// SetSource sets where the fetcher reads blocks: raw JSON from the node
// decoded by its chain profile, or archives. It must be set before
// indexing.
func (f *Fetcher) SetSource(src source.Source) {
	f.src = src
}

// fetchOnce reads one block and its receipts without retrying.
func (f *Fetcher) fetchOnce(ctx context.Context, height uint64) (*fetchedBlock, error) {
	if f.src == nil {
		return nil, errNoSource
	}
	rctx, cancel := f.rpcCtx(ctx)
	defer cancel()
	b, rs, err := f.src.BlockWithReceipts(rctx, height)
	if err != nil {
		return nil, err
	}
	return fetchedFromModel(b, rs), nil
}

// txWithReceipt is one transaction of a fetched block with its receipt.
type txWithReceipt struct {
	index   int
	tx      *model.Transaction
	receipt *model.Receipt
}

// transactions pairs each transaction with its receipt by the chain's
// transaction hash. Transactions without a receipt are left out.
func (fb *fetchedBlock) transactions() []txWithReceipt {
	byHash := make(map[common.Hash]int, len(fb.receipts))
	for i, r := range fb.receipts {
		byHash[r.TxHash] = i
	}
	out := make([]txWithReceipt, 0, len(fb.block.Transactions))
	for i, tx := range fb.block.Transactions {
		ri, ok := byHash[tx.Hash]
		if !ok {
			continue
		}
		out = append(out, txWithReceipt{index: i, tx: tx, receipt: fb.receipts[ri]})
	}
	return out
}

// SetFeatures sets the handlers of the enabled features. They run for every
// block after its core data is stored, inside the block's transaction.
func (f *Fetcher) SetFeatures(p *feature.Pipeline) {
	f.features = p
}

// Publish sends an event to subscribers. While a block is being indexed the
// event is held back until the block commits.
func (f *Fetcher) Publish(ev events.Event) bool {
	return f.publish(ev)
}

// runFeatures runs the enabled features' handlers for fb.
func (f *Fetcher) runFeatures(ctx context.Context, fb *fetchedBlock) error {
	if f.features == nil {
		return nil
	}
	if fb.prepared != nil {
		return fb.prepared.HandleBlock(ctx, fb.featureBlock())
	}
	return f.features.HandleBlock(ctx, fb.featureBlock())
}

func (fb *fetchedBlock) featureBlock() *feature.Block {
	return &feature.Block{Model: fb.block, Receipts: fb.receipts}
}

// BlockAt reads block n from the node as the model (for chain rules that
// need earlier headers than the index holds).
func (f *Fetcher) BlockAt(ctx context.Context, n uint64) (*model.Block, error) {
	if f.src == nil {
		return nil, errNoSource
	}
	rctx, cancel := f.rpcCtx(ctx)
	defer cancel()
	return source.ReadBlock(rctx, f.src, n)
}

// BalanceAt reads an account's native balance from the node at a block,
// bounded by the RPC timeout.
func (f *Fetcher) BalanceAt(ctx context.Context, addr common.Address, block *big.Int) (*big.Int, error) {
	return f.balanceAt(ctx, addr, block)
}

func (f *Fetcher) BalanceAtHash(ctx context.Context, addr common.Address, hash common.Hash) (*big.Int, error) {
	reader, ok := f.client.(interface {
		BalanceAtHash(context.Context, common.Address, common.Hash) (*big.Int, error)
	})
	if !ok {
		return nil, fmt.Errorf("client does not support balance reads by block hash")
	}
	rctx, cancel := f.rpcCtx(ctx)
	defer cancel()
	return reader.BalanceAtHash(rctx, addr, hash)
}

// SetStateSource chooses the live node for canonical state validation even
// when the block source combines RPC and immutable archives.
func (f *Fetcher) SetStateSource(src source.Source) { f.stateSource = src }
