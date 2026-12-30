// Package balance is the balance.native feature: it keeps the native
// balance history of every account touched by a transaction.
package balance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/rpc"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// Name is the feature name.
const Name = "balance.native"

type balanceFeature struct{}

func (balanceFeature) Name() string       { return Name }
func (balanceFeature) Requires() []string { return nil }
func (balanceFeature) DefaultOn() bool    { return true }

func (balanceFeature) Register(r feature.Registrar) error {
	d := r.Deps()
	w, ok := d.Storage.(port.HistoricalWriter)
	if !ok {
		return fmt.Errorf("storage does not support balance history")
	}
	rd, ok := d.Storage.(port.HistoricalReader)
	if !ok {
		return fmt.Errorf("storage does not support balance history")
	}
	rc, ok := d.Storage.(port.BalanceRecordChecker)
	if !ok {
		return fmt.Errorf("storage does not support balance history")
	}
	if d.BalanceAt == nil && d.NativeBalances == nil {
		return fmt.Errorf("no node balance reader")
	}
	var st settings
	if err := d.DecodeSettings(Name, &st); err != nil {
		return err
	}
	logger := d.Logger
	if logger == nil {
		logger = zap.NewNop()
	}
	prefetch, _ := d.Storage.(port.BalancePrefetcher) // optional
	journal, _ := d.Storage.(port.ExecutionBalanceJournal)
	r.OnBlock(&handler{
		deps: d,
		w:    w, r: rd, records: rc, prefetch: prefetch,
		accounting: chains.AccountingOf(d.Profile), journal: journal,
		balanceAt: d.BalanceAt, blocks: d.Blocks(), logger: logger,
		allowPrunedState: st.AllowPrunedState,
	})
	return nil
}

// ReadsState implements feature.StateReader: an account seen for the first
// time starts from the node's balance before the block.
func (balanceFeature) ReadsState() bool { return true }

// settings are the feature's features.balance.native section.
type settings struct {
	// AllowPrunedState permits missing state at startup and while indexing:
	// new accounts then start from 0 and unavailable resyncs are skipped.
	// Otherwise every required balance read must succeed before commit.
	AllowPrunedState bool `yaml:"allow_pruned_state"`
}

func init() { feature.Register(balanceFeature{}) }

type handler struct {
	journal          port.ExecutionBalanceJournal
	deps             feature.Deps
	w                port.HistoricalWriter
	r                port.HistoricalReader
	records          port.BalanceRecordChecker
	prefetch         port.BalancePrefetcher // nil when the store reads each account
	accounting       chains.NativeAccounting
	balanceAt        func(ctx context.Context, addr common.Address, block *big.Int) (*big.Int, error)
	blocks           chains.AccountingEnv
	logger           *zap.Logger
	allowPrunedState bool
}

// HandleBlock applies the native balance changes of the block, as the chain
// profile's accounting rules derive them (who pays gas, where the tip and
// base fee go, which value moves are visible). An account seen for the
// first time starts from the node's balance before the block. If a change
// would make a balance negative, the indexed balance has diverged from the
// chain: the account is reset to the node's balance after the block. So is
// the gas payer of a blob transaction whose receipt carries no blob gas
// price, since the accounting cannot count that fee.
//
// Storage and required node-read errors fail the block, so its transaction
// rolls back and the live loop retries it. Only allow_pruned_state permits
// an answered node error to start a new account from 0 or skip a resync;
// transport errors always fail the block.
func (h *handler) HandleBlock(ctx context.Context, b *feature.Block) error {
	if h.deps.NativeBalances != nil {
		return h.applyExecutionBalances(ctx, b)
	}
	n := b.Model.Number
	deltas, err := h.accounting.NativeDeltas(ctx, b.Model, b.Receipts, h.blocks)
	if err != nil {
		return fmt.Errorf("native balance changes of block %d: %w", n, err)
	}

	merged := mergeDeltas(deltas)
	return h.applyDeltas(ctx, b, merged)
}

func (h *handler) applyDeltas(ctx context.Context, b *feature.Block, merged []chains.BalanceDelta) error {
	n := b.Model.Number
	if h.prefetch != nil {
		// Read every changed account at once instead of one by one.
		if err := h.prefetch.PrefetchBalances(ctx, sortedAddresses(changedAccounts(b, merged))); err != nil {
			return fmt.Errorf("read balances of block %d: %w", n, err)
		}
	}

	initialized := map[common.Address]bool{}
	initialize := func(addr common.Address) error {
		if initialized[addr] {
			return nil
		}
		if err := h.ensureInitialized(ctx, addr, n); err != nil {
			return fmt.Errorf("initialize balance of %s at block %d: %w", addr.Hex(), n, err)
		}
		initialized[addr] = true
		return nil
	}
	diverged := map[common.Address]bool{}
	for _, d := range merged {
		if d.Delta.Sign() == 0 || diverged[d.Address] {
			continue
		}
		if err := initialize(d.Address); err != nil {
			return err
		}
		err := h.w.UpdateBalance(ctx, d.Address, n, d.Delta, d.TxHash)
		switch {
		case errors.Is(err, port.ErrNegativeBalance):
			diverged[d.Address] = true
		case err != nil:
			return fmt.Errorf("update balance of %s by %s (%s, tx %s): %w", d.Address.Hex(), d.Delta, d.Reason, d.TxHash.Hex(), err)
		}
	}
	// Reset after every change of the block, so that each account is read
	// once and its last record is the node's balance.
	causes := map[common.Address]resyncCause{}
	for _, addr := range unpricedBlobPayers(b) {
		// The fee may be the payer's only change of the block.
		if err := initialize(addr); err != nil {
			return err
		}
		// A missing blob fee leaves a balance too high, so it does not
		// explain one that would have become negative.
		if !diverged[addr] {
			causes[addr] = causeUnpricedBlobGas
			diverged[addr] = true
		}
	}
	for _, addr := range sortedAddresses(diverged) {
		cause, ok := causes[addr]
		if !ok {
			cause = causeNegativeBalance
		}
		if err := h.resync(ctx, addr, n, cause); err != nil {
			return err
		}
	}

	if n == 0 {
		if err := h.initGenesisMiner(ctx, b.Model.Miner); err != nil {
			return fmt.Errorf("initialize genesis balances: %w", err)
		}
	}
	return nil
}

// resyncCause says why an indexed balance no longer follows the chain.
type resyncCause string

const (
	// causeNegativeBalance: a change would have made the balance negative.
	causeNegativeBalance resyncCause = "negative balance"
	// causeUnpricedBlobGas: the source gave no blob gas price, so the
	// block's changes lack the blob fee.
	causeUnpricedBlobGas resyncCause = "blob gas price unknown"
)

// changedAccounts returns the accounts whose balance the block changes: those
// of merged and the payers of a blob fee that merged does not hold.
func changedAccounts(b *feature.Block, merged []chains.BalanceDelta) map[common.Address]bool {
	changed := map[common.Address]bool{}
	for _, d := range merged {
		if d.Delta.Sign() != 0 {
			changed[d.Address] = true
		}
	}
	for _, addr := range unpricedBlobPayers(b) {
		changed[addr] = true
	}
	return changed
}

// unpricedBlobPayers returns the gas payers of the block's blob transactions
// whose receipt carries no blob gas price. A receipt of another transaction
// type may report blob gas for a chain's own purpose; it pays no blob fee. Sources that derive
// receipts from consensus data cannot price blob gas without the chain's blob
// schedule. Failed transactions pay it too.
func unpricedBlobPayers(b *feature.Block) []common.Address {
	var payers []common.Address
	for i, tx := range b.Model.Transactions {
		if i >= len(b.Receipts) || b.Receipts[i] == nil {
			continue
		}
		if r := b.Receipts[i]; len(tx.BlobHashes) > 0 && r.BlobGasUsed > 0 && r.BlobGasPrice == nil {
			payers = append(payers, chains.GasPayer(tx))
		}
	}
	return payers
}

// sortedAddresses returns the keys of set in order, so resets happen in the
// same order every run.
func sortedAddresses(set map[common.Address]bool) []common.Address {
	out := make([]common.Address, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out
}

// unanswered reports whether a node read failed without the node answering
// (connection, timeout, HTTP error), as opposed to a JSON-RPC error the
// node returned, such as missing state of an old block.
func unanswered(err error) bool {
	var answered rpc.Error
	return err != nil && !errors.As(err, &answered)
}

// mergeDeltas sums the changes of each account per transaction (gas and
// value of the same transaction become one history entry), keeping the
// order in which accounts first appear.
func mergeDeltas(deltas []chains.BalanceDelta) []chains.BalanceDelta {
	type key struct {
		addr common.Address
		tx   common.Hash
	}
	index := map[key]int{}
	var out []chains.BalanceDelta
	for _, d := range deltas {
		k := key{d.Address, d.TxHash}
		if i, ok := index[k]; ok {
			out[i].Delta = new(big.Int).Add(out[i].Delta, d.Delta)
			out[i].Reason += "+" + d.Reason
			continue
		}
		index[k] = len(out)
		d.Delta = new(big.Int).Set(d.Delta)
		out = append(out, d)
	}
	return out
}

// resync resets a diverged account to the node's balance after block n.
// Missing state aborts the block unless allow_pruned_state is set.
func (h *handler) resync(ctx context.Context, addr common.Address, n uint64, cause resyncCause) error {
	balance, err := h.balanceAt(ctx, addr, new(big.Int).SetUint64(n))
	if err != nil && (!h.allowPrunedState || unanswered(err)) {
		return fmt.Errorf("read balance of diverged %s at block %d: %w", addr.Hex(), n, err)
	}
	if err != nil {
		h.logger.Warn("Indexed balance diverged and the node keeps no balance of the block",
			zap.String("address", addr.Hex()), zap.Uint64("block", n), zap.String("cause", string(cause)), zap.Error(err))
		return nil
	}
	// An unpriced blob fee is expected of its source, so it is not a warning
	// once the balance is right again.
	log := h.logger.Warn
	if cause == causeUnpricedBlobGas {
		log = h.logger.Debug
	}
	log("Indexed balance diverged from the chain; reset to the node balance",
		zap.String("address", addr.Hex()), zap.Uint64("block", n), zap.String("cause", string(cause)), zap.String("balance", balance.String()))
	if err := h.w.SetBalance(ctx, addr, n, balance); err != nil {
		return fmt.Errorf("reset balance of %s at block %d: %w", addr.Hex(), n, err)
	}
	return nil
}

// ensureInitialized seeds the balance of an account seen for the first time
// with the node's balance before this block.
func (h *handler) ensureInitialized(ctx context.Context, addr common.Address, block uint64) error {
	// The stored record only: GetAddressBalance answers an account without
	// one with its genesis balance, which misses every change before this
	// block.
	recorded, err := h.records.HasBalanceRecord(ctx, addr)
	if err != nil {
		return fmt.Errorf("failed to check address balance: %w", err)
	}
	if recorded {
		return nil
	}

	at := big.NewInt(0)
	if block > 0 {
		at = new(big.Int).SetUint64(block - 1)
	}
	balance, err := h.balanceAt(ctx, addr, at)
	if err != nil && (!h.allowPrunedState || unanswered(err)) {
		return err
	}
	if err != nil {
		// The operator explicitly permits approximate balances without state.
		h.logger.Warn("The node keeps no balance of the previous block; starting from 0",
			zap.String("address", addr.Hex()), zap.Uint64("block", block), zap.Error(err))
		balance = big.NewInt(0)
	}
	return h.w.SetBalance(ctx, addr, block, balance)
}

// initGenesisMiner records the genesis balance of block 0's miner, which
// typically holds a genesis allocation without sending a transaction.
func (h *handler) initGenesisMiner(ctx context.Context, miner common.Address) error {
	recorded, err := h.records.HasBalanceRecord(ctx, miner)
	if err != nil {
		return fmt.Errorf("failed to check miner balance: %w", err)
	}
	if recorded {
		return nil
	}
	balance, err := h.balanceAt(ctx, miner, big.NewInt(0))
	if err != nil && (!h.allowPrunedState || unanswered(err)) {
		return err
	}
	if err != nil {
		h.logger.Warn("The node keeps no genesis state; the genesis miner's balance is not recorded",
			zap.String("address", miner.Hex()), zap.Error(err))
		return nil
	}
	if balance.Sign() > 0 {
		if err := h.w.SetBalance(ctx, miner, 0, balance); err != nil {
			return fmt.Errorf("failed to set genesis miner balance: %w", err)
		}
	}
	return nil
}
