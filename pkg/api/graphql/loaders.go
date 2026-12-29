package graphql

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// maxReceiptsPerRequest is the most receipts one request reads through its
// loader. Transaction.receipt is selectable on unpaged lists
// (Block.transactions), which the complexity limit counts as one row.
const maxReceiptsPerRequest int = 10_000

// errTooManyReceipts is the error of the receipts past maxReceiptsPerRequest.
var errTooManyReceipts = fmt.Errorf("a request reads at most %d receipts; ask for fewer transactions", maxReceiptsPerRequest)

// receiptLoader reads the receipts one request asks for in batches. A
// resolver adds the hash it needs and returns a thunk calling get; graphql-go
// runs every resolver before the first thunk
// (TestThunksOfSiblingFieldsCollectBeforeTheFirstRuns), so the first get reads
// all of them with one GetReceipts call. It lives as long as the request and
// reads with the request's context, so from the request's query snapshot
// where the store has one (port.ReadSnapshot).
//
// A request gets at most one error from it, however many receipts it cannot
// answer: the number of errors must not grow with the number of transactions.
type receiptLoader struct {
	store  port.Reader
	logger *zap.Logger
	limit  int

	mu      sync.Mutex
	pending []common.Hash
	// entries holds every hash to read or read, at most limit: a nil receipt
	// until it is read and for one that is missing.
	entries map[common.Hash]*model.Receipt
	// reported is set once the request has had its error.
	reported bool
}

func newReceiptLoader(store port.Reader, logger *zap.Logger) *receiptLoader {
	return &receiptLoader{store: store, logger: logger, limit: maxReceiptsPerRequest, entries: map[common.Hash]*model.Receipt{}}
}

// add queues hash for the next read, unless the request is at its cap.
func (l *receiptLoader) add(hash common.Hash) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.entries[hash]; ok || len(l.entries) >= l.limit {
		return
	}
	l.entries[hash] = nil
	l.pending = append(l.pending, hash)
}

// get returns the receipt of an added hash, nil when there is none, reading
// every queued hash first. ctx is the request's; once it has ended nothing
// more is read.
func (l *receiptLoader) get(ctx context.Context, hash common.Hash) (*model.Receipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, l.report(err)
	}
	if len(l.pending) > 0 {
		l.read(ctx)
	}
	receipt, ok := l.entries[hash]
	if !ok {
		return nil, l.report(errTooManyReceipts)
	}
	return receipt, nil
}

// report returns err the first time and nil after that.
func (l *receiptLoader) report(err error) error {
	if l.reported {
		return nil
	}
	l.reported = true
	return err
}

// read reads the queued hashes. A receipt that cannot be read answers null
// without an error, like a missing one, as reading them one by one did: a
// batch that fails is logged once, and nothing is read again.
func (l *receiptLoader) read(ctx context.Context) {
	hashes := l.pending
	l.pending = nil
	receipts, err := l.fetch(ctx, hashes)
	if len(receipts) != len(hashes) && (err == nil || errors.Is(err, port.ErrNotFound)) {
		err = fmt.Errorf("the store answered %d receipts for %d hashes", len(receipts), len(hashes))
	}
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		l.logger.Warn("failed to read receipts", zap.Int("receipts", len(hashes)), zap.Error(err))
	}
	if len(receipts) != len(hashes) {
		return
	}
	for i, hash := range hashes {
		l.entries[hash] = receipts[i]
	}
}

// fetch is GetReceipts with a panic turned into an error, so that it fails
// the batch the same way.
func (l *receiptLoader) fetch(ctx context.Context, hashes []common.Hash) (receipts []*model.Receipt, err error) {
	defer func() {
		if v := recover(); v != nil {
			receipts, err = nil, fmt.Errorf("reading receipts panicked: %v", v)
		}
	}()
	return l.store.GetReceipts(ctx, hashes)
}

// maxInternalCallsPerRequest is the most internal transactions one request
// reads from stored call frames. internalTransactions can be selected under
// any number of aliases, and each may list a whole block's frames.
const maxInternalCallsPerRequest int = 10_000

// errTooManyInternalCalls is the error of the lists past
// maxInternalCallsPerRequest.
var errTooManyInternalCalls = fmt.Errorf("a request reads at most %d internal transactions; ask for fewer transactions", maxInternalCallsPerRequest)

// callBudget is what is left of maxInternalCallsPerRequest for one request.
// The first list that does not fit closes it, so that nothing more is read,
// and only that one carries the error.
type callBudget struct {
	mu     sync.Mutex
	left   int
	closed bool
}

func newCallBudget() *callBudget { return &callBudget{left: maxInternalCallsPerRequest} }

func (b *callBudget) open() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.closed
}

// take reserves n calls.
func (b *callBudget) take(n uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || int(n) > b.left {
		b.closed = true
		return errTooManyInternalCalls
	}
	b.left -= int(n)
	return nil
}

type callBudgetKey struct{}

type receiptLoaderKey struct{}

// withLoaders returns the context of one request with its loaders.
func (s *Schema) withLoaders(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, callBudgetKey{}, newCallBudget())
	return context.WithValue(ctx, receiptLoaderKey{}, newReceiptLoader(s.storage, s.logger))
}

// loadReceipt queues the receipt of a transaction map and returns the thunk
// that answers it, converted by value. A context without loaders (a schema run
// without Handler) reads it on its own.
func (s *Schema) loadReceipt(ctx context.Context, tx map[string]interface{}, value func(*model.Receipt) interface{}) (interface{}, error) {
	text, ok := tx[txKeyHash].(string)
	if !ok {
		return nil, nil
	}
	hash := common.HexToHash(text)
	l, ok := ctx.Value(receiptLoaderKey{}).(*receiptLoader)
	if !ok {
		l = newReceiptLoader(s.storage, s.logger)
	}
	l.add(hash)
	return func() (interface{}, error) {
		receipt, err := l.get(ctx, hash)
		if err != nil || receipt == nil || !receiptOfBlock(receipt, tx) {
			return nil, err
		}
		return value(receipt), nil
	}, nil
}

// receiptOfBlock reports whether receipt can be the one of the transaction
// map's block. Without a query snapshot a reorganization can replace the block
// between the two reads. A side that records no block hash is not compared.
func receiptOfBlock(receipt *model.Receipt, tx map[string]interface{}) bool {
	text, _ := tx[txKeyBlockHash].(string)
	block := common.HexToHash(text)
	return block == (common.Hash{}) || receipt.BlockHash == (common.Hash{}) || receipt.BlockHash == block
}

// Keys of the maps transactionToMap builds that the Transaction resolvers
// read.
const (
	txKeyHash            = "hash"
	txKeyReceipt         = "receipt"
	txKeyContractAddress = "contractAddress"
	txKeyBlockHash       = "blockHash"
)

// resolveTransactionReceipt answers Transaction.receipt: the receipt the
// parent resolver already set (a removed block's, or one read with the
// transaction), else the stored one, or null.
func (s *Schema) resolveTransactionReceipt(p graphql.ResolveParams) (interface{}, error) {
	tx, ok := p.Source.(map[string]interface{})
	if !ok {
		return nil, nil
	}
	if receipt, set := tx[txKeyReceipt]; set {
		return receipt, nil
	}
	return s.loadReceipt(p.Context, tx, func(r *model.Receipt) interface{} {
		return s.receiptToMap(gethconv.ReceiptToGeth(r))
	})
}

// resolveTransactionContractAddress answers Transaction.contractAddress.
// transactionToMap sets it to null for a call; for a contract creation it is
// in the receipt.
func (s *Schema) resolveTransactionContractAddress(p graphql.ResolveParams) (interface{}, error) {
	tx, ok := p.Source.(map[string]interface{})
	if !ok {
		return nil, nil
	}
	if address, set := tx[txKeyContractAddress]; set {
		return address, nil
	}
	if receipt, set := tx[txKeyReceipt]; set {
		if m, ok := receipt.(map[string]interface{}); ok {
			return m[txKeyContractAddress], nil
		}
		return nil, nil
	}
	return s.loadReceipt(p.Context, tx, func(r *model.Receipt) interface{} {
		if r.ContractAddress == nil {
			return nil
		}
		return r.ContractAddress.Hex()
	})
}
