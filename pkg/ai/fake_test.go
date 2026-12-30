package ai

import (
	"context"
	"math/big"
	"slices"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// fakeStore keeps a small indexed history and counts what is read from it:
// calls is the calls made, rows the records they returned.
type fakeStore struct {
	height   uint64
	txs      map[common.Hash]*model.Transaction
	receipts map[common.Hash]*model.Receipt
	index    map[common.Address][]common.Hash // oldest first
	sent     map[common.Address][]*port.ERC20Transfer
	received map[common.Address][]*port.ERC20Transfer
	balances map[common.Address]*big.Int
	tokens   map[common.Address]*port.TokenMetadata
	created  map[common.Address]*port.ContractCreation
	verified map[common.Address]*port.ContractVerification
	states   map[string]port.FeatureState

	calls, rows int
	onCall      func(name string) error
	// deaf is a store that reads on after its context has ended.
	deaf bool
}

func newFake() *fakeStore {
	complete := port.FeatureState{Active: true}
	return &fakeStore{
		txs: map[common.Hash]*model.Transaction{}, receipts: map[common.Hash]*model.Receipt{},
		index: map[common.Address][]common.Hash{}, sent: map[common.Address][]*port.ERC20Transfer{},
		received: map[common.Address][]*port.ERC20Transfer{}, balances: map[common.Address]*big.Int{},
		tokens: map[common.Address]*port.TokenMetadata{}, created: map[common.Address]*port.ContractCreation{},
		verified: map[common.Address]*port.ContractVerification{},
		states:   map[string]port.FeatureState{"address.index": complete, "balance.native": complete, "token.transfers": complete},
	}
}

func addr(n int) common.Address { return common.BigToAddress(big.NewInt(int64(0x1000 + n))) }

func hashOf(n int) common.Hash { return common.BigToHash(big.NewInt(int64(0x100000 + n))) }

// send records a successful transaction of value from one account to another,
// one block each, and returns it.
func (s *fakeStore) send(from, to common.Address, value int64, logs ...*model.Log) *model.Transaction {
	n := len(s.txs) + 1
	s.height++
	block := s.height
	tx := &model.Transaction{Hash: hashOf(n), From: from, To: &to, Value: big.NewInt(value), BlockNumber: block}
	for i, log := range logs {
		log.TxHash, log.BlockNumber, log.Index = tx.Hash, block, uint(i)
	}
	s.txs[tx.Hash] = tx
	s.receipts[tx.Hash] = &model.Receipt{TxHash: tx.Hash, Status: model.ReceiptStatusSuccessful, GasUsed: 21000,
		EffectiveGasPrice: big.NewInt(2), Logs: logs, BlockNumber: block}
	s.index[from] = append(s.index[from], tx.Hash)
	if to != from {
		s.index[to] = append(s.index[to], tx.Hash)
	}
	return tx
}

// create records a deployment by from with value. A successful one records
// the contract and, as the stores do, indexes the transaction under from only.
func (s *fakeStore) create(from, contract common.Address, value int64, ok bool) *model.Transaction {
	n := len(s.txs) + 1
	s.height++
	tx := &model.Transaction{Hash: hashOf(n), From: from, Value: big.NewInt(value), BlockNumber: s.height,
		Input: []byte{0x60, 0x80, 0x60, 0x40, 0x52}}
	created := contract
	receipt := &model.Receipt{TxHash: tx.Hash, ContractAddress: &created, BlockNumber: s.height}
	if ok {
		receipt.Status = model.ReceiptStatusSuccessful
		s.created[contract] = &port.ContractCreation{ContractAddress: contract, Creator: from, TransactionHash: tx.Hash, BlockNumber: s.height}
	}
	s.txs[tx.Hash], s.receipts[tx.Hash] = tx, receipt
	s.index[from] = append(s.index[from], tx.Hash)
	return tx
}

// transfer records an indexed token transfer.
func (s *fakeStore) transfer(token, from, to common.Address, value int64) {
	s.height++
	t := &port.ERC20Transfer{ContractAddress: token, From: from, To: to, Value: big.NewInt(value),
		TransactionHash: hashOf(500000 + int(s.height)), BlockNumber: s.height}
	s.sent[from] = append(s.sent[from], t)
	s.received[to] = append(s.received[to], t)
}

func transferLog(token, from, to common.Address, value int64) *model.Log {
	return &model.Log{Address: token, Data: common.BigToHash(big.NewInt(value)).Bytes(), Topics: []common.Hash{
		common.HexToHash(port.ERC20TransferTopic), common.BytesToHash(from[:]), common.BytesToHash(to[:])}}
}

func (s *fakeStore) call(ctx context.Context, name string, rows int) error {
	s.calls++
	s.rows += rows
	if s.onCall != nil {
		if err := s.onCall(name); err != nil {
			return err
		}
	}
	if s.deaf {
		return nil
	}
	return ctx.Err()
}

func (s *fakeStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	return s.height, s.call(ctx, "height", 1)
}

func (s *fakeStore) FeatureStates(ctx context.Context) (map[string]port.FeatureState, error) {
	return s.states, s.call(ctx, "features", 1)
}

func (s *fakeStore) GetTransaction(ctx context.Context, h common.Hash) (*model.Transaction, *port.TxLocation, error) {
	if err := s.call(ctx, "tx", 1); err != nil {
		return nil, nil, err
	}
	tx, ok := s.txs[h]
	if !ok {
		return nil, nil, port.ErrNotFound
	}
	return tx, &port.TxLocation{BlockHeight: tx.BlockNumber}, nil
}

func (s *fakeStore) GetReceipt(ctx context.Context, h common.Hash) (*model.Receipt, error) {
	if err := s.call(ctx, "receipt", 1); err != nil {
		return nil, err
	}
	r, ok := s.receipts[h]
	if !ok {
		return nil, port.ErrNotFound
	}
	return r, nil
}

func (s *fakeStore) GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	if err := s.call(ctx, "txs", len(hashes)); err != nil {
		return nil, nil, err
	}
	txs, locs := make([]*model.Transaction, len(hashes)), make([]*port.TxLocation, len(hashes))
	var missing error
	for i, h := range hashes {
		if tx, ok := s.txs[h]; ok {
			txs[i], locs[i] = tx, &port.TxLocation{BlockHeight: tx.BlockNumber}
		} else {
			missing = port.ErrNotFound
		}
	}
	return txs, locs, missing
}

func (s *fakeStore) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	if err := s.call(ctx, "receipts", len(hashes)); err != nil {
		return nil, err
	}
	out := make([]*model.Receipt, len(hashes))
	var missing error
	for i, h := range hashes {
		if out[i] = s.receipts[h]; out[i] == nil {
			missing = port.ErrNotFound
		}
	}
	return out, missing
}

// page cuts items at the cursor, which is the index of the next item.
func page[T any](items []T, p port.Page) ([]T, string) {
	from, _ := strconv.Atoi(p.After)
	// As the stores do, a page holds at most 100 entries.
	limit := p.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	to := min(from+limit, len(items))
	if to < len(items) {
		return items[from:to], strconv.Itoa(to)
	}
	return items[from:to], ""
}

func (s *fakeStore) GetTransactionsByAddressNewestFirst(ctx context.Context, a common.Address, p port.Page) ([]common.Hash, string, error) {
	newest := slices.Clone(s.index[a])
	slices.Reverse(newest)
	out, next := page(newest, p)
	return out, next, s.call(ctx, "index", len(out))
}

func (s *fakeStore) GetERC20TransfersByAddress(ctx context.Context, a common.Address, isFrom bool, p port.Page) ([]*port.ERC20Transfer, string, error) {
	list := s.received[a]
	if isFrom {
		list = s.sent[a]
	}
	out, next := page(list, p)
	return out, next, s.call(ctx, "transfers", len(out))
}

func (s *fakeStore) HasBalanceRecord(ctx context.Context, a common.Address) (bool, error) {
	return s.balances[a] != nil, s.call(ctx, "hasBalance", 1)
}

// GetAddressBalance answers 0 without a record, as the stores do.
func (s *fakeStore) GetAddressBalance(ctx context.Context, a common.Address, _ uint64) (*big.Int, error) {
	if b := s.balances[a]; b != nil {
		return b, s.call(ctx, "balance", 1)
	}
	return new(big.Int), s.call(ctx, "balance", 1)
}

func lookup[T any](m map[common.Address]*T, a common.Address) (*T, error) {
	if v, ok := m[a]; ok {
		return v, nil
	}
	return nil, port.ErrNotFound
}

func (s *fakeStore) GetTokenMetadata(ctx context.Context, a common.Address) (*port.TokenMetadata, error) {
	if err := s.call(ctx, "metadata", 1); err != nil {
		return nil, err
	}
	return lookup(s.tokens, a)
}

func (s *fakeStore) GetContractCreation(ctx context.Context, a common.Address) (*port.ContractCreation, error) {
	if err := s.call(ctx, "creation", 1); err != nil {
		return nil, err
	}
	return lookup(s.created, a)
}

func (s *fakeStore) GetContractVerification(ctx context.Context, a common.Address) (*port.ContractVerification, error) {
	if err := s.call(ctx, "verification", 1); err != nil {
		return nil, err
	}
	return lookup(s.verified, a)
}

type fakeAnomalies struct {
	findings []anomaly.Finding
	limit    int
}

func (r *fakeAnomalies) RecentAnomalies(_ context.Context, subject anomaly.Subject, maxBlock uint64, limit int) ([]anomaly.Finding, error) {
	r.limit = limit
	var out []anomaly.Finding
	for _, f := range r.findings {
		if f.Subject() == subject.String() && f.BlockNumber() <= maxBlock {
			out = append(out, f)
		}
	}
	return out, nil
}

func finding(t testing.TB, subject anomaly.Subject, block uint64, rule string) anomaly.Finding {
	t.Helper()
	f, err := anomaly.NewFinding(anomaly.FindingParams{DetectorID: "detector", DetectorVersion: "1",
		Category: anomaly.CategoryGovernance, Severity: anomaly.SeverityHigh, Score: anomaly.ScoreScale / 2,
		ChainID: 1, BlockNumber: &block, BlockHash: hashOf(int(block)), Subject: subject, RuleKey: rule,
		Evidence: []anomaly.EvidenceRef{anomaly.BlockEvidence(hashOf(int(block)))}})
	require.NoError(t, err)
	return f
}

func newFacade(t testing.TB, s Store, opts Options) *Facade {
	t.Helper()
	f, err := New(s, opts)
	require.NoError(t, err)
	return f
}
