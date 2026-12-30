package ai

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The indexing features whose completeness the answers depend on.
const (
	featureAddressIndex   = "address.index"
	featureNativeBalance  = "balance.native"
	featureTokenTransfers = "token.transfers"
)

// indexedTx is a transaction of an account with its records.
type indexedTx struct {
	tx      *model.Transaction
	block   uint64
	receipt *model.Receipt // nil when not read or not in the store
	// filtered is a success that the query that listed the transaction
	// already checked, so that no receipt was read.
	filtered bool
}

// succeeded says that the transaction is known to have succeeded.
func (e indexedTx) succeeded() bool {
	return e.filtered || e.receipt != nil && e.receipt.Status == model.ReceiptStatusSuccessful
}

// window is the newest part of an account's history.
type window struct {
	// txs are newest first, those above the answer's height left out.
	txs []indexedTx
	// creation is the transaction that created the account, when it is a
	// contract and the address index does not list that transaction.
	creation *indexedTx
	more     bool
	missing  int // entries without a transaction or a receipt
}

// creation reads the record of how addr was created; nil when it is no
// recorded contract, or was created above height.
func (f *Facade) creation(ctx context.Context, addr common.Address, height uint64) (*port.ContractCreation, error) {
	r, ok := f.store.(creationReader)
	if !ok {
		return nil, nil
	}
	var c *port.ContractCreation
	err := f.query(ctx, func(ctx context.Context) (err error) {
		c, err = r.GetContractCreation(ctx, addr)
		return err
	})
	switch {
	case errors.Is(err, port.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read the contract creation: %w", err)
	case c.BlockNumber > height:
		return nil, nil
	}
	return c, nil
}

// listWindow is the last limit entries of addr's index.
func (f *Facade) listWindow(ctx context.Context, idx port.AddressTransactionsNewestFirst, addr common.Address, limit int) ([]common.Hash, bool, error) {
	var hashes []common.Hash
	var next string
	err := f.query(ctx, func(ctx context.Context) (err error) {
		hashes, next, err = idx.GetTransactionsByAddressNewestFirst(ctx, addr, port.FirstPage(limit))
		return err
	})
	if err != nil {
		return nil, false, fmt.Errorf("read the address index: %w", err)
	}
	return hashes, next != "", nil
}

// readRecords reads the transactions of hashes and their receipts, in two
// reads. With filtered, the listing query returned successful transactions
// only, so receipts are read only for those without a recipient, whose
// receipt names the created contract or, for one not from the query, may say
// that it failed.
func (f *Facade) readRecords(ctx context.Context, hashes []common.Hash, height uint64, filtered bool) (window, error) {
	var w window
	if len(hashes) == 0 {
		return w, nil
	}
	var txs []*model.Transaction
	var locations []*port.TxLocation
	err := f.query(ctx, func(ctx context.Context) (err error) {
		txs, locations, err = f.store.GetTransactions(ctx, hashes)
		return err
	})
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return w, fmt.Errorf("read transactions: %w", err)
	}
	var wanted []common.Hash
	for i, hash := range hashes {
		if !filtered || i < len(txs) && txs[i] != nil && txs[i].To == nil {
			wanted = append(wanted, hash)
		}
	}
	receipts := map[common.Hash]*model.Receipt{}
	if len(wanted) > 0 {
		var found []*model.Receipt
		err := f.query(ctx, func(ctx context.Context) (err error) {
			found, err = f.store.GetReceipts(ctx, wanted)
			return err
		})
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return w, fmt.Errorf("read receipts: %w", err)
		}
		for i, r := range found {
			if r != nil {
				receipts[wanted[i]] = r
			}
		}
	}
	for i, hash := range hashes {
		if i >= len(txs) || i >= len(locations) || txs[i] == nil || locations[i] == nil {
			w.missing++
			continue
		}
		if locations[i].BlockHeight > height {
			continue
		}
		entry := indexedTx{tx: txs[i], block: locations[i].BlockHeight, receipt: receiptOf(receipts[hash], locations[i]),
			filtered: filtered && txs[i].To != nil}
		if entry.receipt == nil && !entry.filtered {
			w.missing++
		}
		w.txs = append(w.txs, entry)
	}
	return w, nil
}

// receiptOf is receipt if it is of the block location names. Without a
// snapshot a reorganization can put the receipt of another block beside a
// transaction; nil then.
func receiptOf(receipt *model.Receipt, location *port.TxLocation) *model.Receipt {
	if receipt == nil || receipt.BlockHash != (common.Hash{}) && receipt.BlockHash != location.BlockHash {
		return nil
	}
	return receipt
}

// recipient is where the value of a transaction goes: its recipient, or the
// contract it created when it succeeded. Nil otherwise.
func recipient(e indexedTx) *common.Address {
	if e.tx.To != nil {
		return e.tx.To
	}
	if e.succeeded() && e.receipt != nil {
		return e.receipt.ContractAddress
	}
	return nil
}

func amount(v *big.Int) Amount {
	if v == nil {
		return ""
	}
	return Amount(v.String())
}

// tokenTransfer reads a log as a Transfer of a token: three topics and a
// word of data for an amount, four topics for a single token.
func (f *Facade) tokenTransfer(log *model.Log) (Transfer, *big.Int, bool) {
	if log == nil || len(log.Topics) < 3 || len(log.Topics) > 4 || log.Topics[0] != transferTopic {
		return Transfer{}, nil, false
	}
	if f.opts.CoinContract != nil && log.Address == *f.opts.CoinContract {
		return Transfer{}, nil, false
	}
	t := Transfer{LogIndex: log.Index, Token: log.Address,
		From: common.BytesToAddress(log.Topics[1].Bytes()), To: common.BytesToAddress(log.Topics[2].Bytes())}
	if len(log.Topics) == 4 {
		t.TokenID = amount(new(big.Int).SetBytes(log.Topics[3].Bytes()))
		return t, nil, true
	}
	if len(log.Data) < common.HashLength {
		return Transfer{}, nil, false
	}
	value := new(big.Int).SetBytes(log.Data[:common.HashLength])
	t.Amount = amount(value)
	return t, value, true
}

var transferTopic = common.HexToHash(port.ERC20TransferTopic)
