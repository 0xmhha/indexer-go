package graphql

import (
	"context"
	"math/big"
	"runtime"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	gql "github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// bigBlockStore serves one block of many transactions, every one with a
// receipt.
type bigBlockStore struct {
	*mockStorage
	block *model.Block
}

func newBigBlockStore(transactions int) *bigBlockStore {
	b := &model.Block{Number: 1, Hash: common.Hash{1}}
	for i := 0; i < transactions; i++ {
		b.Transactions = append(b.Transactions, &model.Transaction{
			Hash: common.BigToHash(big.NewInt(int64(i + 1))), To: &loaderTarget,
		})
	}
	return &bigBlockStore{mockStorage: &mockStorage{latestHeight: 1}, block: b}
}

func (s *bigBlockStore) GetBlock(context.Context, uint64) (*model.Block, error) { return s.block, nil }

func (s *bigBlockStore) GetReceipts(_ context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	out := make([]*model.Receipt, len(hashes))
	for i, h := range hashes {
		out[i] = &model.Receipt{TxHash: h, BlockHash: s.block.Hash, Status: 1}
	}
	return out, nil
}

// TestOverTheReceiptCapIsOneError: however many receipts are over the cap,
// the request gets one error, the others answer null, and it costs no more
// than reading all of them would.
func TestOverTheReceiptCapIsOneError(t *testing.T) {
	if testing.Short() {
		t.Skip("long: resolves 100,000 transactions twice")
	}
	const transactions = 100_000
	schema, err := NewSchema(newBigBlockStore(transactions), zap.NewNop())
	require.NoError(t, err)

	run := func(limit int) (*gql.Result, uint64) {
		loader := newReceiptLoader(schema.storage, zap.NewNop())
		loader.limit = limit
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		res := gql.Do(gql.Params{
			Schema: schema.Schema(), RequestString: `{ block(number: "1") { transactions { receipt { status } } } }`,
			Context: context.WithValue(context.Background(), receiptLoaderKey{}, loader),
		})
		runtime.ReadMemStats(&after)
		return res, after.TotalAlloc - before.TotalAlloc
	}
	answered := func(res *gql.Result) (n int) {
		block := res.Data.(map[string]interface{})["block"].(map[string]interface{})
		for _, tx := range block["transactions"].([]interface{}) {
			if tx.(map[string]interface{})["receipt"] != nil {
				n++
			}
		}
		return n
	}

	all, allBytes := run(transactions)
	require.Empty(t, all.Errors)
	require.Equal(t, transactions, answered(all))

	over, overBytes := run(maxReceiptsPerRequest)
	require.Len(t, over.Errors, 1)
	assert.Equal(t, errTooManyReceipts.Error(), over.Errors[0].Message)
	assert.Equal(t, maxReceiptsPerRequest, answered(over))
	assert.Less(t, overBytes, allBytes)
}

// TestEndedRequestStopsReadingReceipts: once the request's context has ended
// a thunk reads nothing; the request gets its error once.
func TestEndedRequestStopsReadingReceipts(t *testing.T) {
	c := newLoaderChain(t, 1)
	l := newReceiptLoader(c.store, zap.NewNop())
	txs := c.blocks[0].Transactions
	l.add(txs[0].Hash)
	l.add(txs[1].Hash)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := l.get(ctx, txs[0].Hash)
	require.ErrorIs(t, err, context.Canceled)
	r, err := l.get(ctx, txs[1].Hash)
	require.NoError(t, err)
	assert.Nil(t, r)
	assert.Empty(t, c.store.reads())
}

type receiptsFunc struct {
	*callCountStore
	receipts func(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error)
}

func (s *receiptsFunc) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	s.count("GetReceipts")
	return s.receipts(ctx, hashes)
}

const receiptsOfBlock1 = `{ block(number: "1") { transactions { contractAddress receipt { status } } } }`

const noReceiptsOfBlock1 = `{"data":{"block":{"transactions":[
	{"contractAddress":null,"receipt":null},{"contractAddress":null,"receipt":null}]}}}`

// TestFailedReceiptBatchAnswersNull: a batch that fails, panics or answers
// the wrong number of items answers null without an error, is logged once
// and is not retried one hash at a time.
func TestFailedReceiptBatchAnswersNull(t *testing.T) {
	c := newLoaderChain(t, 2)
	for name, receipts := range map[string]func(context.Context, []common.Hash) ([]*model.Receipt, error){
		"error": func(_ context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
			return make([]*model.Receipt, len(hashes)), context.DeadlineExceeded
		},
		"panic": func(context.Context, []common.Hash) ([]*model.Receipt, error) { panic("broken store") },
		"short result": func(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
			return c.store.PebbleStorage.GetReceipts(ctx, hashes[:1])
		},
	} {
		t.Run(name, func(t *testing.T) {
			core, logs := observer.New(zap.WarnLevel)
			h, err := NewHandler(&receiptsFunc{callCountStore: c.store, receipts: receipts}, zap.New(core))
			require.NoError(t, err)
			c.store.reset()
			out, err := h.ExecuteQueryJSON(receiptsOfBlock1, nil)
			require.NoError(t, err)
			assert.JSONEq(t, noReceiptsOfBlock1, string(out))
			assert.Equal(t, map[string]int{"GetReceipts": 1}, c.store.reads())
			assert.Equal(t, 1, logs.FilterMessage("failed to read receipts").Len())
		})
	}
}

// TestReceiptsOfAnotherBlockAnswerNull: without a query snapshot a
// reorganization can replace the block between the transaction read and the
// receipt read. A receipt of another block is not the transaction's; one
// that records no block is.
func TestReceiptsOfAnotherBlockAnswerNull(t *testing.T) {
	c := newLoaderChain(t, 2)
	rewrite := func(block common.Hash) func(context.Context, []common.Hash) ([]*model.Receipt, error) {
		return func(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
			out, err := c.store.PebbleStorage.GetReceipts(ctx, hashes)
			for _, r := range out {
				r.BlockHash = block
			}
			return out, err
		}
	}
	run := func(block common.Hash) string {
		h, err := NewHandler(&receiptsFunc{callCountStore: c.store, receipts: rewrite(block)}, zap.NewNop())
		require.NoError(t, err)
		out, err := h.ExecuteQueryJSON(receiptsOfBlock1, nil)
		require.NoError(t, err)
		return string(out)
	}
	assert.JSONEq(t, noReceiptsOfBlock1, run(common.Hash{0xee}))
	unrecorded := run(common.Hash{})
	assert.Contains(t, unrecorded, `"status":1`)
	assert.Contains(t, unrecorded, created(c.blocks[0].Transactions[1].Hash).Hex())
}

// TestTransactionWithoutBlockHashKeepsItsReceipt: a transaction read without
// a location has no block to compare with.
func TestTransactionWithoutBlockHashKeepsItsReceipt(t *testing.T) {
	receipt := &model.Receipt{BlockHash: common.Hash{2}}
	for _, tx := range []map[string]interface{}{
		{}, {txKeyBlockHash: common.Hash{}.Hex()}, {txKeyBlockHash: common.Hash{2}.Hex()},
	} {
		assert.True(t, receiptOfBlock(receipt, tx), "%v", tx)
	}
	assert.False(t, receiptOfBlock(receipt, map[string]interface{}{txKeyBlockHash: common.Hash{3}.Hex()}))
}

// TestReceiptBatchUsesTheRequestContext: the batch reads with the context of
// the request, which carries its query snapshot.
func TestReceiptBatchUsesTheRequestContext(t *testing.T) {
	type requestKey struct{}
	c := newLoaderChain(t, 1)
	var seen interface{}
	h, err := NewHandler(&receiptsFunc{callCountStore: c.store, receipts: func(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
		seen = ctx.Value(requestKey{})
		return c.store.PebbleStorage.GetReceipts(ctx, hashes)
	}}, zap.NewNop())
	require.NoError(t, err)
	res := h.Execute(context.WithValue(context.Background(), requestKey{}, "request"), receiptsOfBlock1, nil)
	require.Empty(t, res.Errors)
	assert.Equal(t, "request", seen)
}

var _ port.Reader = (*receiptsFunc)(nil)
