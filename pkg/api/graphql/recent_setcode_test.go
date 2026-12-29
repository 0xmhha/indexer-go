package graphql

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// TestRecentSetCodeTransactionsFillTheLimit: the limit counts transactions,
// however many authorizations each carries.
func TestRecentSetCodeTransactionsFillTheLimit(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	want := saveSetCodeTransactions(t, st, 4, 7)
	h, err := NewHandler(st, zap.NewNop())
	require.NoError(t, err)

	res := h.ExecuteQuery(`{ recentSetCodeTransactions(limit: 3) { hash } }`, nil)
	require.Empty(t, res.Errors)
	var got []string
	for _, tx := range res.Data.(map[string]interface{})["recentSetCodeTransactions"].([]interface{}) {
		got = append(got, tx.(map[string]interface{})["hash"].(string))
	}
	assert.Equal(t, want[:3], got)
}

// saveSetCodeTransactions stores n blocks of one SetCode transaction with
// auths authorizations each, and returns their hashes newest first.
func saveSetCodeTransactions(t *testing.T, st *storage.PebbleStorage, n, auths int) []string {
	t.Helper()
	ctx := context.Background()
	to := common.HexToAddress("0x0000000000000000000000000000000000007b01")
	var newest []string
	for b := uint64(1); b <= uint64(n); b++ {
		hash := common.BigToHash(new(big.Int).SetUint64(b))
		require.NoError(t, st.SetBlock(ctx, &model.Block{Number: b, Hash: common.BigToHash(new(big.Int).SetUint64(100 + b)),
			Transactions: []*model.Transaction{{Hash: hash, Type: 4, BlockNumber: b, To: &to, Value: new(big.Int), ChainID: big.NewInt(1)}}}))
		for i := range auths {
			require.NoError(t, st.SaveSetCodeAuthorization(ctx, &port.SetCodeAuthorizationRecord{
				TxHash: hash, BlockNumber: b, AuthIndex: i, TargetAddress: to,
				ChainID: big.NewInt(1), R: big.NewInt(1), S: big.NewInt(1), Applied: true,
			}))
		}
		newest = append([]string{hash.Hex()}, newest...)
	}
	return newest
}

// failingTransactions answers the read of one transaction with err.
type failingTransactions struct {
	*storage.PebbleStorage
	failed common.Hash
	err    error
}

func (f *failingTransactions) GetTransaction(ctx context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, error) {
	if hash == f.failed {
		return nil, nil, f.err
	}
	return f.PebbleStorage.GetTransaction(ctx, hash)
}

// saveSetCodeBlock stores block 1 with n SetCode transactions of two
// authorizations each, and returns their hashes in block order. The order of
// the hashes is the reverse of it.
func saveSetCodeBlock(t *testing.T, st *storage.PebbleStorage, n int) []string {
	t.Helper()
	ctx := context.Background()
	to := common.HexToAddress("0x0000000000000000000000000000000000007b01")
	block := &model.Block{Number: 1, Hash: common.BigToHash(big.NewInt(101))}
	var hashes []string
	for i := range n {
		hash := common.BigToHash(big.NewInt(int64(n - i)))
		block.Transactions = append(block.Transactions, &model.Transaction{
			Hash: hash, Type: 4, BlockNumber: 1, Index: uint(i), To: &to, Value: new(big.Int), ChainID: big.NewInt(1),
		})
		hashes = append(hashes, hash.Hex())
	}
	require.NoError(t, st.SetBlock(ctx, block))
	for i, tx := range block.Transactions {
		for a := range 2 {
			require.NoError(t, st.SaveSetCodeAuthorization(ctx, &port.SetCodeAuthorizationRecord{
				TxHash: tx.Hash, BlockNumber: 1, TxIndex: uint64(i), AuthIndex: a, TargetAddress: to,
				ChainID: big.NewInt(1), R: big.NewInt(1), S: big.NewInt(1), Applied: true,
			}))
		}
	}
	return hashes
}

// setCodeTransactionHashes runs a SetCode transaction list query.
func setCodeTransactionHashes(t *testing.T, h *Handler, field, args string) ([]string, []string) {
	t.Helper()
	res := h.ExecuteQuery("{ "+field+args+" { hash } }", nil)
	var errs []string
	for _, e := range res.Errors {
		errs = append(errs, e.Message)
	}
	var got []string
	if data, ok := res.Data.(map[string]interface{}); ok {
		list, _ := data[field].([]interface{})
		for _, tx := range list {
			got = append(got, tx.(map[string]interface{})["hash"].(string))
		}
	}
	return got, errs
}

// TestSetCodeTransactionsInBlockOrder: the transactions of a block are listed
// in the order of the block.
func TestSetCodeTransactionsInBlockOrder(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	want := saveSetCodeBlock(t, st, 10)
	h, err := NewHandler(st, zap.NewNop())
	require.NoError(t, err)

	got, errs := setCodeTransactionHashes(t, h, "setCodeTransactionsInBlock", `(blockNumber: "1")`)
	require.Empty(t, errs)
	assert.Equal(t, want, got)
}

// TestSetCodeTransactionListsOfFailedReads: a transaction that is not stored
// is left out of a list; a read that fails fails the query.
func TestSetCodeTransactionListsOfFailedReads(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	hashes := saveSetCodeBlock(t, st, 3)
	store := &failingTransactions{PebbleStorage: st, failed: common.HexToHash(hashes[1])}
	h, err := NewHandler(store, zap.NewNop())
	require.NoError(t, err)

	for field, args := range map[string]string{
		"setCodeTransactionsInBlock": `(blockNumber: "1")`,
		"recentSetCodeTransactions":  `(limit: 3)`,
	} {
		store.err = port.ErrNotFound
		got, errs := setCodeTransactionHashes(t, h, field, args)
		require.Empty(t, errs, field)
		assert.ElementsMatch(t, []string{hashes[0], hashes[2]}, got, field)

		store.err = &port.StoreError{Cause: errors.New("disk broke")}
		got, errs = setCodeTransactionHashes(t, h, field, args)
		assert.Equal(t, []string{publicerror.Internal}, errs, field)
		assert.Empty(t, got, field)
	}
}

// GetRecentSetCodeTransactionHashes records the limit recentSetCodeTransactions
// reads with, for the tokenRecorder's limit checks.
func (r *tokenRecorder) GetRecentSetCodeTransactionHashes(_ context.Context, limit int) ([]common.Hash, error) {
	r.note("recentSetCodeTransactions", limit)
	return nil, nil
}
