package balance

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// missingState is a node's answer for a block whose state it dropped.
type missingState struct{}

func (missingState) Error() string  { return "missing trie node" }
func (missingState) ErrorCode() int { return -32000 }

var (
	blobPayer = common.Address{1}
	blobFee   = big.NewInt(30)
)

// blobBlock is block 5 with one blob transaction of blobPayer whose receipt
// carries price (nil when the source could not derive it).
func blobBlock(price *big.Int, status uint64) *feature.Block {
	return &feature.Block{
		Model: &model.Block{Number: 5, Transactions: []*model.Transaction{{From: blobPayer, BlobHashes: []common.Hash{{1}}}}},
		Receipts: []*model.Receipt{{
			Status: status, BlobGasUsed: 10, BlobGasPrice: price,
		}},
	}
}

type blobReads struct {
	blocks []uint64
	after  error // answer for the balance after block 5
}

func (r *blobReads) balanceAt(_ context.Context, _ common.Address, block *big.Int) (*big.Int, error) {
	r.blocks = append(r.blocks, block.Uint64())
	if block.Uint64() == 5 {
		if r.after != nil {
			return nil, r.after
		}
		return big.NewInt(100 - 2 - 30), nil
	}
	return big.NewInt(100), nil
}

func blobHandler(reads *blobReads, store *preparationRecords, gas int64, logger *zap.Logger) *handler {
	// The accounting saw only the execution gas when the price is unknown.
	return &handler{
		records: store, w: store, balanceAt: reads.balanceAt, logger: logger,
		accounting: preparationAccounting{{Address: blobPayer, Delta: big.NewInt(-gas), Reason: "gas"}},
	}
}

func TestUnpricedBlobGasResetsThePayer(t *testing.T) {
	for _, status := range []uint64{0, 1} {
		reads := &blobReads{}
		store := &preparationRecords{balances: map[common.Address]*big.Int{}}
		h := blobHandler(reads, store, 2, zap.NewNop())
		require.NoError(t, h.HandleBlock(context.Background(), blobBlock(nil, status)))
		require.Equal(t, []uint64{4, 5}, reads.blocks, "one read before the block, one after it")
		require.Equal(t, big.NewInt(68), store.balances[blobPayer])
	}
}

// A payer whose other changes sum to nothing is still reset.
func TestUnpricedBlobGasResetsAPayerWithoutChanges(t *testing.T) {
	reads := &blobReads{}
	store := &preparationRecords{balances: map[common.Address]*big.Int{blobPayer: big.NewInt(100)}}
	h := blobHandler(reads, store, 0, zap.NewNop())
	require.NoError(t, h.HandleBlock(context.Background(), blobBlock(nil, 1)))
	require.Equal(t, []uint64{5}, reads.blocks)
	require.Equal(t, big.NewInt(68), store.balances[blobPayer])
}

// The first record of an account is its balance before the block, also when
// the fee is the only change: earlier blocks are answered from it.
func TestUnpricedBlobGasRecordsTheBalanceBeforeTheBlock(t *testing.T) {
	reads := &blobReads{}
	store := &firstRecord{preparationRecords: &preparationRecords{balances: map[common.Address]*big.Int{}}}
	h := blobHandler(reads, store.preparationRecords, 0, zap.NewNop())
	h.w = store
	require.NoError(t, h.HandleBlock(context.Background(), blobBlock(nil, 1)))
	require.Equal(t, []uint64{4, 5}, reads.blocks)
	require.Equal(t, big.NewInt(100), store.first)
	require.Equal(t, big.NewInt(68), store.balances[blobPayer])
}

// Preparation reads that balance too, by the parent's hash: the node may have
// dropped the state before the block when the writer reaches it.
func TestPreparedUnpricedBlobGasReadsThePayer(t *testing.T) {
	reads := &blobReads{}
	store := &firstRecord{preparationRecords: &preparationRecords{balances: map[common.Address]*big.Int{}}}
	h := blobHandler(reads, store.preparationRecords, 0, zap.NewNop())
	h.w = store
	block := blobBlock(nil, 1)
	block.Model.ParentHash = common.Hash{4}
	var prepared []common.Address
	h.deps = feature.Deps{PrepareConcurrency: 1, BalanceAtHash: func(_ context.Context, addr common.Address, hash common.Hash) (*big.Int, error) {
		require.Equal(t, common.Hash{4}, hash)
		prepared = append(prepared, addr)
		return big.NewInt(100), nil
	}}
	p, err := h.PrepareBlock(context.Background(), block)
	require.NoError(t, err)
	require.Equal(t, []common.Address{blobPayer}, prepared)
	require.NoError(t, p.Handler.HandleBlock(context.Background(), block))
	require.Equal(t, []uint64{5}, reads.blocks, "the writer reads the balance after the block only")
	require.Equal(t, big.NewInt(100), store.first)
	require.Equal(t, big.NewInt(68), store.balances[blobPayer])
}

// firstRecord keeps the first balance written.
type firstRecord struct {
	*preparationRecords
	first *big.Int
}

func (r *firstRecord) SetBalance(ctx context.Context, addr common.Address, block uint64, balance *big.Int) error {
	if r.first == nil {
		r.first = balance
	}
	return r.preparationRecords.SetBalance(ctx, addr, block, balance)
}

func TestPricedBlobGasReadsNothingMore(t *testing.T) {
	reads := &blobReads{}
	store := &preparationRecords{balances: map[common.Address]*big.Int{blobPayer: big.NewInt(100)}}
	h := blobHandler(reads, store, 32, zap.NewNop())
	require.NoError(t, h.HandleBlock(context.Background(), blobBlock(blobFee, 1)))
	require.Empty(t, reads.blocks, "a priced receipt must not cause a node call")
	require.Equal(t, big.NewInt(68), store.balances[blobPayer])
}

// Some chains report blob gas in receipts of ordinary transactions, which pay
// no blob fee: they must need no state of the node.
func TestBlobGasOfAnotherTransactionTypeReadsNothing(t *testing.T) {
	reads := &blobReads{}
	store := &preparationRecords{balances: map[common.Address]*big.Int{blobPayer: big.NewInt(100)}}
	block := blobBlock(nil, 1)
	block.Model.Transactions[0].BlobHashes = nil
	require.NoError(t, blobHandler(reads, store, 2, zap.NewNop()).HandleBlock(context.Background(), block))
	require.Empty(t, reads.blocks)
	require.Equal(t, big.NewInt(98), store.balances[blobPayer])
}

// negativeRecords refuses every change as one below zero.
type negativeRecords struct{ *preparationRecords }

func (negativeRecords) UpdateBalance(context.Context, common.Address, uint64, *big.Int, common.Hash) error {
	return port.ErrNegativeBalance
}

// A balance that would have become negative is a divergence of its own and
// stays a warning when the payer also lacks a blob gas price.
func TestNegativeBalanceOfABlobPayerIsReported(t *testing.T) {
	core, logs := observer.New(zapcore.WarnLevel)
	reads := &blobReads{}
	store := &preparationRecords{balances: map[common.Address]*big.Int{blobPayer: big.NewInt(1)}}
	h := blobHandler(reads, store, 2, zap.New(core))
	h.w = negativeRecords{store}
	require.NoError(t, h.HandleBlock(context.Background(), blobBlock(nil, 1)))
	require.Equal(t, []uint64{5}, reads.blocks, "reset once")
	require.Equal(t, 1, logs.Len())
	require.Equal(t, string(causeNegativeBalance), logs.All()[0].ContextMap()["cause"])
}

func TestUnpricedBlobGasWithoutState(t *testing.T) {
	t.Run("fails the block", func(t *testing.T) {
		reads := &blobReads{after: missingState{}}
		store := &preparationRecords{balances: map[common.Address]*big.Int{blobPayer: big.NewInt(100)}}
		err := blobHandler(reads, store, 2, zap.NewNop()).HandleBlock(context.Background(), blobBlock(nil, 1))
		require.ErrorIs(t, err, missingState{})
		require.ErrorContains(t, err, "read balance of diverged")
	})
	t.Run("allow_pruned_state warns and goes on", func(t *testing.T) {
		core, logs := observer.New(zapcore.WarnLevel)
		reads := &blobReads{after: missingState{}}
		store := &preparationRecords{balances: map[common.Address]*big.Int{blobPayer: big.NewInt(100)}}
		h := blobHandler(reads, store, 2, zap.New(core))
		h.allowPrunedState = true
		require.NoError(t, h.HandleBlock(context.Background(), blobBlock(nil, 1)))
		require.Equal(t, big.NewInt(98), store.balances[blobPayer], "the blob fee stays uncounted")
		require.Equal(t, 1, logs.Len())
		require.Equal(t, string(causeUnpricedBlobGas), logs.All()[0].ContextMap()["cause"])
	})
	t.Run("allow_pruned_state does not permit an unanswered read", func(t *testing.T) {
		broken := errors.New("connection reset")
		reads := &blobReads{after: broken}
		store := &preparationRecords{balances: map[common.Address]*big.Int{blobPayer: big.NewInt(100)}}
		h := blobHandler(reads, store, 2, zap.NewNop())
		h.allowPrunedState = true
		require.ErrorIs(t, h.HandleBlock(context.Background(), blobBlock(nil, 1)), broken)
	})
}
