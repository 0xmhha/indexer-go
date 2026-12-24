package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

// stableNetHeight is a live StableNet block holding a type 2 and a fee
// delegation (0x16) transaction.
const stableNetHeight = 33

// privateCause stands for what a driver says when it fails; no client may
// read it.
const privateCause = "placeholder-driver-cause"

// stableNetStore returns a store holding that block and its receipts.
func stableNetStore(t *testing.T) (*storage.PebbleStorage, *model.Block, []*model.Receipt) {
	t.Helper()
	raw, err := os.ReadFile("../../../x/stablenet/testdata/live_vectors.json")
	require.NoError(t, err)
	var v struct {
		Blocks   map[string]json.RawMessage `json:"blocks"`
		Receipts map[string]json.RawMessage `json:"receipts"`
	}
	require.NoError(t, json.Unmarshal(raw, &v))
	p := stablenet.New()
	b, err := p.DecodeBlock(v.Blocks["33"])
	require.NoError(t, err)
	rs, err := p.DecodeReceipts(v.Receipts["33"])
	require.NoError(t, err)
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	require.NoError(t, st.SetBlock(ctx, b))
	require.NoError(t, st.SetLatestHeight(ctx, stableNetHeight))
	for _, r := range rs {
		require.NoError(t, st.SetReceipt(ctx, r))
	}
	return st, b, rs
}

// faultyStore fails or falsifies reads. moved is how many receipt reads name
// another block, as a reorganization between two reads would.
type faultyStore struct {
	port.QueryStore
	blockErr, txErr, receiptErr, heightErr error
	moved                                  int
	replaced                               int  // transaction reads that find another transaction
	miscounted                             bool // receipt reads return one too many
	receiptReads                           int
}

func (s *faultyStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	if s.heightErr != nil {
		return 0, s.heightErr
	}
	return s.QueryStore.GetLatestHeight(ctx)
}

func (s *faultyStore) GetBlock(ctx context.Context, n uint64) (*model.Block, error) {
	if s.blockErr != nil {
		return nil, s.blockErr
	}
	return s.QueryStore.GetBlock(ctx, n)
}

func (s *faultyStore) GetBlockByHash(ctx context.Context, h common.Hash) (*model.Block, error) {
	if s.blockErr != nil {
		return nil, s.blockErr
	}
	return s.QueryStore.GetBlockByHash(ctx, h)
}

func (s *faultyStore) GetTransaction(ctx context.Context, h common.Hash) (*model.Transaction, *port.TxLocation, error) {
	if s.txErr != nil {
		return nil, nil, s.txErr
	}
	tx, location, err := s.QueryStore.GetTransaction(ctx, h)
	if s.replaced > 0 && err == nil {
		s.replaced--
		other := *tx
		other.Hash = common.Hash{2}
		tx = &other
	}
	return tx, location, err
}

func (s *faultyStore) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	s.receiptReads++
	if s.receiptErr != nil {
		return make([]*model.Receipt, len(hashes)), s.receiptErr
	}
	receipts, err := s.QueryStore.GetReceipts(ctx, hashes)
	if s.moved > 0 {
		s.moved--
		for _, r := range receipts {
			r.BlockHash = common.Hash{1}
		}
	}
	if s.miscounted {
		receipts = append(receipts, &model.Receipt{})
	}
	return receipts, err
}

func storeFailure() error { return &port.StoreError{Cause: errors.New(privateCause)} }

func readHandler(t *testing.T, store port.QueryStore) *Handler {
	t.Helper()
	h := NewHandler(store, zap.NewNop())
	t.Cleanup(h.Close)
	return h
}

// readers calls each of the three readers of model_read.go for what is at
// stableNetHeight.
func readers(h *Handler, b *model.Block) map[string]func() (json.RawMessage, *Error) {
	ctx := context.Background()
	read := func(ctx context.Context) (*model.Block, error) { return h.storage.GetBlock(ctx, stableNetHeight) }
	return map[string]func() (json.RawMessage, *Error){
		"block": func() (json.RawMessage, *Error) { return h.blockResult(ctx, read, true) },
		"transaction": func() (json.RawMessage, *Error) {
			return h.transactionResult(ctx, b.Transactions[1].Hash)
		},
		"receipt": func() (json.RawMessage, *Error) { return h.receiptResult(ctx, b.Transactions[1].Hash) },
	}
}

func TestModelReadResults(t *testing.T) {
	st, b, rs := stableNetStore(t)
	h := readHandler(t, st)
	ctx := context.Background()
	read := func(ctx context.Context) (*model.Block, error) { return st.GetBlock(ctx, stableNetHeight) }

	// The stored values are what is written: they went through the codec.
	stored, err := st.GetBlock(ctx, stableNetHeight)
	require.NoError(t, err)
	receipts, err := st.GetReceipts(ctx, []common.Hash{b.Transactions[0].Hash, b.Transactions[1].Hash})
	require.NoError(t, err)

	for _, full := range []bool{false, true} {
		want, err := jsonv2.Block(stored, jsonv2.BlockOptions{FullTransactions: full, Receipts: receipts})
		require.NoError(t, err)
		got, rpcErr := h.blockResult(ctx, read, full)
		require.Nil(t, rpcErr)
		assert.JSONEq(t, string(want), string(got), "full %v", full)
	}

	for i, tx := range stored.Transactions {
		at := &jsonv2.Location{BlockHash: b.Hash, BlockNumber: b.Number, Index: uint(i)}
		want, err := jsonv2.Transaction(tx, at, receipts[i])
		require.NoError(t, err)
		got, rpcErr := h.transactionResult(ctx, tx.Hash)
		require.Nil(t, rpcErr)
		assert.JSONEq(t, string(want), string(got))
		var fields map[string]any
		require.NoError(t, json.Unmarshal(got, &fields))
		assert.Equal(t, "0x"+rs[i].EffectiveGasPrice.Text(16), fields["gasPrice"])

		want, err = jsonv2.Receipt(receipts[i], tx)
		require.NoError(t, err)
		got, rpcErr = h.receiptResult(ctx, tx.Hash)
		require.Nil(t, rpcErr)
		assert.JSONEq(t, string(want), string(got))
	}

	height, ok, rpcErr := h.latestHeight(ctx)
	require.Nil(t, rpcErr)
	assert.True(t, ok)
	assert.EqualValues(t, stableNetHeight, height)
}

func TestModelReadNone(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	h := readHandler(t, st)
	_, b, _ := stableNetStore(t)
	for name, call := range readers(h, b) {
		got, rpcErr := call()
		require.Nil(t, rpcErr, name)
		assert.Equal(t, "null", string(got), name)
	}
	_, ok, rpcErr := h.latestHeight(context.Background())
	require.Nil(t, rpcErr)
	assert.False(t, ok)
}

func TestModelReadMissingReceipt(t *testing.T) {
	st, b, _ := stableNetStore(t)
	h := readHandler(t, &faultyStore{QueryStore: st, receiptErr: port.ErrNotFound})
	calls := readers(h, b)

	got, rpcErr := calls["transaction"]()
	require.Nil(t, rpcErr)
	var tx map[string]any
	require.NoError(t, json.Unmarshal(got, &tx))
	assert.NotContains(t, tx, "gasPrice")
	assert.Contains(t, tx, "maxFeePerGas")

	got, rpcErr = calls["block"]()
	require.Nil(t, rpcErr)
	var block struct {
		Transactions []map[string]any `json:"transactions"`
	}
	require.NoError(t, json.Unmarshal(got, &block))
	require.Len(t, block.Transactions, 2)
	assert.NotContains(t, block.Transactions[1], "gasPrice")

	got, rpcErr = calls["receipt"]()
	require.Nil(t, rpcErr)
	assert.Equal(t, "null", string(got))
}

func TestModelReadStoreFailures(t *testing.T) {
	st, b, _ := stableNetStore(t)
	for _, tc := range []struct {
		name  string
		store faultyStore
		fails []string
	}{
		{"block", faultyStore{blockErr: storeFailure()}, []string{"block"}},
		{"transaction", faultyStore{txErr: storeFailure()}, []string{"transaction", "receipt"}},
		{"receipts", faultyStore{receiptErr: storeFailure()}, []string{"block", "transaction", "receipt"}},
		{"receipt count", faultyStore{miscounted: true}, []string{"block", "transaction", "receipt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.store
			store.QueryStore = st
			calls := readers(readHandler(t, &store), b)
			for _, name := range tc.fails {
				got, rpcErr := calls[name]()
				require.NotNil(t, rpcErr, name)
				assert.Nil(t, got, name)
				assert.Equal(t, InternalError, rpcErr.Code, name)
				answer, err := json.Marshal(rpcErr)
				require.NoError(t, err)
				assert.NotContains(t, string(answer), privateCause, name)
			}
		})
	}
	h := readHandler(t, &faultyStore{QueryStore: st, heightErr: storeFailure()})
	_, _, rpcErr := h.latestHeight(context.Background())
	require.NotNil(t, rpcErr)
	assert.Equal(t, InternalError, rpcErr.Code)
}

// TestModelReadMovedBlock: a receipt of another block is read once more, and
// a second disagreement is a failure rather than a mixed answer.
func TestModelReadMovedBlock(t *testing.T) {
	st, b, _ := stableNetStore(t)
	for _, name := range []string{"block", "transaction", "receipt"} {
		t.Run(name, func(t *testing.T) {
			want, rpcErr := readers(readHandler(t, st), b)[name]()
			require.Nil(t, rpcErr)

			once := &faultyStore{QueryStore: st, moved: 1}
			got, rpcErr := readers(readHandler(t, once), b)[name]()
			require.Nil(t, rpcErr)
			assert.JSONEq(t, string(want), string(got))
			assert.Equal(t, 2, once.receiptReads)

			always := &faultyStore{QueryStore: st, moved: 100}
			_, rpcErr = readers(readHandler(t, always), b)[name]()
			require.NotNil(t, rpcErr)
			assert.Equal(t, InternalError, rpcErr.Code)
			assert.Equal(t, 2, always.receiptReads)
		})
	}
}

// TestModelReadReplacedTransaction: a transaction found at a location that a
// reorganization gave to another one is not answered.
func TestModelReadReplacedTransaction(t *testing.T) {
	st, b, _ := stableNetStore(t)
	for _, name := range []string{"transaction", "receipt"} {
		want, rpcErr := readers(readHandler(t, st), b)[name]()
		require.Nil(t, rpcErr)
		got, rpcErr := readers(readHandler(t, &faultyStore{QueryStore: st, replaced: 1}), b)[name]()
		require.Nil(t, rpcErr, name)
		assert.JSONEq(t, string(want), string(got), name)
		_, rpcErr = readers(readHandler(t, &faultyStore{QueryStore: st, replaced: 100}), b)[name]()
		require.NotNil(t, rpcErr, name)
		assert.Equal(t, InternalError, rpcErr.Code, name)
	}
}
