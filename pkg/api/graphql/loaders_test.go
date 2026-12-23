package graphql

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var (
	loaderSender = common.HexToAddress("0x1111111111111111111111111111111111111111")
	loaderTarget = common.HexToAddress("0x2222222222222222222222222222222222222222")
)

// callCountStore counts the reads of the methods the tests look at.
type callCountStore struct {
	*storage.PebbleStorage
	mu    sync.Mutex
	calls map[string]int
	// orphan is returned by the orphan reads when set.
	orphan *port.OrphanedBlock
}

func (s *callCountStore) count(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name]++
}

func (s *callCountStore) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = map[string]int{}
}

// reads returns the counted methods and how often each ran.
func (s *callCountStore) reads() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for k, v := range s.calls {
		out[k] = v
	}
	return out
}

func (s *callCountStore) GetReceipt(ctx context.Context, h common.Hash) (*model.Receipt, error) {
	s.count("GetReceipt")
	return s.PebbleStorage.GetReceipt(ctx, h)
}

func (s *callCountStore) GetReceipts(ctx context.Context, h []common.Hash) ([]*model.Receipt, error) {
	s.count("GetReceipts")
	return s.PebbleStorage.GetReceipts(ctx, h)
}

func (s *callCountStore) GetOrphanedBlock(context.Context, common.Hash) (*port.OrphanedBlock, error) {
	if s.orphan == nil {
		return nil, port.ErrNotFound
	}
	return s.orphan, nil
}

func (s *callCountStore) GetOrphanedTransaction(context.Context, common.Hash) ([]*port.OrphanedBlock, error) {
	return []*port.OrphanedBlock{s.orphan}, nil
}

// loaderChain is blocks of two transactions each: a call and a contract
// creation. The receipt of the last block's call is not stored.
type loaderChain struct {
	store   *callCountStore
	handler *Handler
	blocks  []*model.Block
	missing common.Hash
}

func created(tx common.Hash) common.Address { return common.BytesToAddress(tx.Bytes()) }

func newLoaderChain(t *testing.T, blocks int) *loaderChain {
	t.Helper()
	ctx := context.Background()
	pebbleStore, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = pebbleStore.Close() })
	c := &loaderChain{store: &callCountStore{PebbleStorage: pebbleStore, calls: map[string]int{}}}
	for h := 1; h <= blocks; h++ {
		b := &model.Block{Number: uint64(h), Time: uint64(1000 + h), Hash: crypto.Keccak256Hash([]byte{'b', byte(h)})}
		for i, to := range []*common.Address{&loaderTarget, nil} {
			b.Transactions = append(b.Transactions, &model.Transaction{
				Hash: crypto.Keccak256Hash([]byte{'t', byte(h), byte(i)}), From: loaderSender, To: to,
				Value: new(big.Int), BlockHash: b.Hash, BlockNumber: b.Number, Index: uint(i),
				Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
			})
		}
		require.NoError(t, pebbleStore.SetBlock(ctx, b))
		for i, tx := range b.Transactions {
			require.NoError(t, pebbleStore.AddTransactionToAddressIndex(ctx, loaderSender, tx.Hash))
			if h == blocks && i == 0 {
				c.missing = tx.Hash
				continue
			}
			r := &model.Receipt{TxHash: tx.Hash, TxIndex: uint(i), BlockHash: b.Hash, BlockNumber: b.Number, Status: 1, GasUsed: 21000, CumulativeGasUsed: 21000, Logs: []*model.Log{}}
			if tx.To == nil {
				a := created(tx.Hash)
				r.ContractAddress = &a
			}
			require.NoError(t, pebbleStore.SetReceipt(ctx, r))
		}
		c.blocks = append(c.blocks, b)
	}
	require.NoError(t, pebbleStore.SetLatestHeight(ctx, uint64(blocks)))
	c.handler, err = NewHandler(c.store, zap.NewNop())
	require.NoError(t, err)
	c.store.reset()
	return c
}

// post runs a query over HTTP, as a client of /graphql does.
func (c *loaderChain) post(t *testing.T, query string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(`{"query":`+strconv.Quote(query)+`}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), `"errors"`)
	return rec.Body.String()
}

// transactionsIn returns every object with a "hash" and a "receipt" key in v.
func transactionsIn(v interface{}) (out []map[string]interface{}) {
	switch x := v.(type) {
	case map[string]interface{}:
		if _, ok := x["receipt"]; ok {
			if _, ok := x["hash"]; ok {
				return []map[string]interface{}{x}
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, transactionsIn(x[k])...)
		}
	case []interface{}:
		for _, item := range x {
			out = append(out, transactionsIn(item)...)
		}
	}
	return out
}

func (c *loaderChain) assertReceipts(t *testing.T, data interface{}, want int) {
	t.Helper()
	txs := transactionsIn(data)
	require.Len(t, txs, want)
	for _, tx := range txs {
		hash := common.HexToHash(tx["hash"].(string))
		if hash == c.missing {
			assert.Nil(t, tx["receipt"], "no stored receipt answers null")
			continue
		}
		receipt, ok := tx["receipt"].(map[string]interface{})
		if !assert.True(t, ok, "receipt of %s is %v", hash, tx["receipt"]) {
			continue
		}
		assert.Equal(t, tx["receipt"].(map[string]interface{})["transactionHash"], tx["hash"])
		if tx["to"] == nil {
			assert.Equal(t, created(hash).Hex(), tx["contractAddress"])
			assert.Equal(t, tx["contractAddress"], receipt["contractAddress"])
		} else {
			assert.Nil(t, tx["contractAddress"])
		}
	}
}

const txFields = `{ hash to contractAddress receipt { transactionHash contractAddress status } }`

// TestNestedReceiptsAreReadInOneBatch checks every list that holds
// transactions: each answers the stored receipt and reads all of them with
// one batch call, not one per transaction.
func TestNestedReceiptsAreReadInOneBatch(t *testing.T) {
	const blocks = 50
	c := newLoaderChain(t, blocks)
	address := loaderSender.Hex()
	for name, tc := range map[string]struct {
		query string
		txs   int
	}{
		"blocks":                 {`{ blocks(pagination: {limit: 50}) { nodes { transactions ` + txFields + ` } } }`, 2 * blocks},
		"block":                  {`{ block(number: "50") { transactions ` + txFields + ` } }`, 2},
		"aliases":                {`{ a: block(number: "1") { transactions ` + txFields + ` } b: block(number: "50") { transactions ` + txFields + ` } }`, 4},
		"blocksRange":            {`{ blocksRange(startNumber: "1", endNumber: "50") { blocks { transactions ` + txFields + ` } } }`, 2 * blocks},
		"blocksRange receipts":   {`{ blocksRange(startNumber: "1", endNumber: "50", includeReceipts: true) { blocks { transactions ` + txFields + ` } } }`, 2 * blocks},
		"transactions":           {`{ transactions(pagination: {limit: 100}) { nodes ` + txFields + ` } }`, 2 * blocks},
		"transactions in range":  {`{ transactions(filter: {blockNumberFrom: "1", blockNumberTo: "50"}, pagination: {limit: 100}) { nodes ` + txFields + ` } }`, 2 * blocks},
		"transactionsByAddress":  {`{ transactionsByAddress(address: "` + address + `", pagination: {limit: 100}) { nodes ` + txFields + ` } }`, 2 * blocks},
		"transaction":            {`{ a: transaction(hash: "` + c.blocks[0].Transactions[1].Hash.Hex() + `") ` + txFields + ` }`, 1},
		"transaction no receipt": {`{ a: transaction(hash: "` + c.blocks[blocks-1].Transactions[0].Hash.Hex() + `") ` + txFields + ` }`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			c.store.reset()
			body := c.post(t, tc.query)
			var out map[string]interface{}
			require.NoError(t, json.Unmarshal([]byte(body), &out))
			c.assertReceipts(t, out["data"], tc.txs)
			reads := map[string]int{"GetReceipts": 1}
			if strings.Contains(tc.query, "transactionsByAddress") {
				reads["GetTransactionsByAddress"] = 1
			}
			assert.Equal(t, reads, c.store.reads())

			// The REST adapter's way into the schema.
			c.store.reset()
			res := c.handler.Execute(context.Background(), tc.query, nil)
			require.Empty(t, res.Errors)
			assert.Equal(t, reads, c.store.reads())
		})
	}

	t.Run("nothing asked for, nothing read", func(t *testing.T) {
		c.store.reset()
		c.post(t, `{ blocks(pagination: {limit: 50}) { nodes { transactions { hash } } } }`)
		assert.Empty(t, c.store.reads())
	})

	t.Run("requests do not share receipts", func(t *testing.T) {
		c.store.reset()
		c.post(t, `{ block(number: "1") { transactions `+txFields+` } }`)
		c.post(t, `{ block(number: "1") { transactions `+txFields+` } }`)
		assert.Equal(t, map[string]int{"GetReceipts": 2}, c.store.reads())
	})
}

// TestOrphanedTransactionsKeepTheirOwnReceipts: a removed block's
// transaction answers the receipt it had there, not the one the same hash has
// on the canonical chain.
func TestOrphanedTransactionsKeepTheirOwnReceipts(t *testing.T) {
	c := newLoaderChain(t, 2)
	b := *c.blocks[0]
	b.Hash = crypto.Keccak256Hash([]byte("removed"))
	call, creation := b.Transactions[0], b.Transactions[1]
	removedContract := common.HexToAddress("0x3333333333333333333333333333333333333333")
	c.store.orphan = &port.OrphanedBlock{Block: &b, Receipts: []*model.Receipt{
		{TxHash: call.Hash, BlockHash: b.Hash, BlockNumber: b.Number, Status: 0, Logs: []*model.Log{}},
		{TxHash: creation.Hash, BlockHash: b.Hash, BlockNumber: b.Number, Status: 0, ContractAddress: &removedContract, Logs: []*model.Log{}},
	}}

	for _, query := range []string{
		`{ orphanedBlock(hash: "` + b.Hash.Hex() + `") { block { transactions { contractAddress receipt { status blockHash } } } } }`,
		`{ orphanedTransaction(hash: "` + creation.Hash.Hex() + `") { transaction { contractAddress receipt { status blockHash } } } }`,
	} {
		body := c.post(t, query)
		assert.Contains(t, body, `"contractAddress":"`+removedContract.Hex()+`","receipt":{"blockHash":"`+b.Hash.Hex()+`","status":0}`, query)
		assert.NotContains(t, body, c.blocks[0].Hash.Hex(), query)
		assert.NotContains(t, body, created(creation.Hash).Hex(), query)
	}

	// A transaction without a removed receipt does not take the canonical one.
	c.store.orphan.Receipts = c.store.orphan.Receipts[:1]
	body := c.post(t, `{ orphanedBlock(hash: "`+b.Hash.Hex()+`") { block { transactions { receipt { status } } } } }`)
	assert.Contains(t, body, `{"receipt":null}`)
}

// TestReceiptsPerRequestAreBounded: past the cap a request reads nothing
// more; the first field over it gets the error, the others answer null.
func TestReceiptsPerRequestAreBounded(t *testing.T) {
	c := newLoaderChain(t, 3)
	l := newReceiptLoader(c.store, zap.NewNop())
	l.limit = 2
	for _, tx := range append(c.blocks[0].Transactions, c.blocks[1].Transactions...) {
		l.add(tx.Hash)
	}
	_, err := l.get(context.Background(), c.blocks[0].Transactions[0].Hash)
	require.NoError(t, err)
	_, err = l.get(context.Background(), c.blocks[1].Transactions[0].Hash)
	require.ErrorIs(t, err, errTooManyReceipts)
	r, err := l.get(context.Background(), c.blocks[1].Transactions[1].Hash)
	require.NoError(t, err)
	assert.Nil(t, r)
	assert.Equal(t, map[string]int{"GetReceipts": 1}, c.store.reads())
}
