package history

import (
	"context"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// maxAddressGroup bounds how many transactions of an address list are read,
// and so held in memory, at once.
const maxAddressGroup = 256

// TransactionBatchReader reads transactions and receipts, one or many at a
// time.
type TransactionBatchReader interface {
	port.BlockReader
	GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error)
	GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error)
}

// AddressEntry is one entry of an address's transaction list. Position is
// what the store resumes the list after, to read the entries that follow.
type AddressEntry struct {
	Position string
	Hash     common.Hash
}

// AddressEntries returns up to n further entries of an address's transaction
// list, in list order, and whether entries may follow them.
type AddressEntries func(ctx context.Context, n int) (entries []AddressEntry, more bool, err error)

// AddressTransactionPage returns the transactions of addr's list that match
// filter: it skips the first skip matches and returns up to limit of the
// following ones, each with its receipt and location. resume is the position
// of the last one returned when a further match exists, else empty. The
// list is read in groups, so a page costs a read per group rather than per
// entry; an entry past the last one needed is never reported as an error.
func AddressTransactionPage(ctx context.Context, s TransactionBatchReader, addr common.Address, filter *port.TransactionFilter,
	skip, limit int, read AddressEntries) (items []*port.TransactionWithReceipt, resume string, err error) {
	var positions []string
	skip = max(skip, 0)
	previous, previousAllMatched := 0, true
	for {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		size := addressGroupSize(skip, limit-len(items), previous, previousAllMatched)
		entries, more, err := read(ctx, size)
		if err != nil {
			return nil, "", err
		}
		group, err := readAddressGroup(ctx, s, entries)
		if err != nil {
			return nil, "", err
		}
		matches := 0
		for i, e := range entries {
			m, ok, err := group.match(ctx, i, addr, filter)
			if err != nil {
				return nil, "", err
			}
			if !ok {
				continue
			}
			matches++
			if skip > 0 {
				skip--
				continue
			}
			if len(items) == limit { // one match more than the page holds
				return items, positions[limit-1], nil
			}
			items, positions = append(items, m), append(positions, e.Position)
		}
		if !more {
			return items, "", nil
		}
		previous, previousAllMatched = size, matches == len(entries)
	}
}

// addressGroupSize is how many entries to read next: what the page still
// needs (the matches to skip, the items missing and one that shows a further
// page), and twice the previous group once the filter rejected entries, so
// a selective filter does not read the list a few entries at a time.
func addressGroupSize(skip, missing, previous int, previousAllMatched bool) int {
	if skip >= maxAddressGroup || missing >= maxAddressGroup {
		return maxAddressGroup
	}
	size := skip + missing + 1
	if !previousAllMatched {
		size = max(size, 2*previous)
	}
	return min(size, maxAddressGroup)
}

// addressGroup is the batch read of one group of list entries.
type addressGroup struct {
	s          TransactionBatchReader
	entries    []AddressEntry
	txs        []*model.Transaction
	locations  []*port.TxLocation
	receipts   []*model.Receipt
	receiptErr error
}

// readAddressGroup reads the transactions and receipts of entries. A failed
// batch does not change the page: what it left out is read alone by match,
// whose error decides, unless ctx ended. Inside a PostgreSQL snapshot a
// failed statement ends the transaction, so the single reads fail too.
func readAddressGroup(ctx context.Context, s TransactionBatchReader, entries []AddressEntry) (*addressGroup, error) {
	g := &addressGroup{s: s, entries: entries}
	if len(entries) == 0 {
		return g, nil
	}
	hashes := make([]common.Hash, len(entries))
	for i, e := range entries {
		hashes[i] = e.Hash
	}
	var err error
	g.txs, g.locations, err = s.GetTransactions(ctx, hashes)
	if err != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("failed to get transaction: %w", ctx.Err())
	}
	g.receipts, g.receiptErr = s.GetReceipts(ctx, hashes)
	if g.receiptErr != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("failed to get receipt: %w", ctx.Err())
	}
	return g, nil
}

// match loads entry i and reports whether it matches filter
// (port.TransactionFilter.MatchTransaction and the fee delegation filter).
// A transaction that is no longer stored does not match.
func (g *addressGroup) match(ctx context.Context, i int, addr common.Address, filter *port.TransactionFilter) (*port.TransactionWithReceipt, bool, error) {
	hash := g.entries[i].Hash
	tx, location, err := g.readTransaction(ctx, i, hash)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("failed to get transaction: %w", err)
	}
	receipt, err := g.receipt(ctx, i, hash)
	if err != nil {
		return nil, false, fmt.Errorf("failed to get receipt: %w", err)
	}
	if !filter.MatchTransaction(tx, receipt, location, addr) {
		return nil, false, nil
	}
	if filter.IsFeeDelegated != nil {
		// The fee payer as the chain profile decoded it.
		if _, ok := chains.FeeDelegationOf(tx); ok != *filter.IsFeeDelegated {
			return nil, false, nil
		}
	}
	return &port.TransactionWithReceipt{Transaction: tx, Receipt: receipt, Location: location}, true, nil
}

// readTransaction returns the transaction of entry i and its location: the
// batch's, or read alone when the batch left it out.
func (g *addressGroup) readTransaction(ctx context.Context, i int, hash common.Hash) (*model.Transaction, *port.TxLocation, error) {
	if i < len(g.txs) && i < len(g.locations) && g.txs[i] != nil {
		return g.txs[i], g.locations[i], nil
	}
	return g.s.GetTransaction(ctx, hash)
}

// transaction is readTransaction for a caller that leaves out what cannot be
// read, whatever the reason.
func (g *addressGroup) transaction(ctx context.Context, i int, hash common.Hash) (*model.Transaction, *port.TxLocation, bool) {
	tx, location, err := g.readTransaction(ctx, i, hash)
	return tx, location, err == nil
}

// receipt returns the receipt of entry i, or nil when none is stored: the
// filter decides what a missing receipt means.
func (g *addressGroup) receipt(ctx context.Context, i int, hash common.Hash) (*model.Receipt, error) {
	if i < len(g.receipts) && g.receipts[i] != nil {
		return g.receipts[i], nil
	}
	// GetReceipts answers ErrNotFound only when every nil item is missing.
	if errors.Is(g.receiptErr, port.ErrNotFound) {
		return nil, nil
	}
	receipt, err := g.s.GetReceipt(ctx, hash)
	if errors.Is(err, port.ErrNotFound) {
		return nil, nil
	}
	return receipt, err
}
