package jsonrpc

// eth_getBalance and idx_getBalance. A balance is answered from what is
// stored only: the node is never asked and the genesis lookup of the store is
// never reached, since an error can become an answer later and a wrong number
// cannot be taken back.

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	methodEthGetBalance = "eth_getBalance"
	methodIdxGetBalance = "idx_getBalance"

	balanceBlockParam = "block"

	// The messages of the -32000 answers of the balance methods.
	msgBlockNotFound       = "block not found"
	msgBalanceNotAvailable = "balance not available"

	msgBalanceFailed = "failed to get the balance"

	// blockZeroPage is how many records of block 0 are read at a time.
	blockZeroPage = 100
)

// balanceDescription is what a client must know of the value.
const balanceDescription = "The balance is the indexed one: with balance.native it follows the changes the chain's accounting sees " +
	"(generic EVM does not see value moved by internal calls until the balance is read again), " +
	"and with allow_pruned_state it is approximate. " +
	`"balance not available" means the store holds no balance to answer: no indexed block changed the account, ` +
	"or the execution state does not cover it."

func blockNotFound() *Error {
	const message = msgBlockNotFound
	return NewError(BlockNotFound, message, nil)
}

// balanceNotAvailable is no failure of the server and carries no data.
func balanceNotAvailable() *Error {
	const message = msgBalanceNotAvailable
	return NewError(BalanceNotAvailable, message, nil)
}

// idxBalance is the answer of idx_getBalance.
type idxBalance struct {
	Address     string `json:"address"`
	Balance     string `json:"balance"`
	BlockNumber string `json:"blockNumber"`
	BlockHash   string `json:"blockHash"`
}

// readBalanceBlock reads the block of a balance: a number, latest or earliest.
func readBalanceBlock(raw json.RawMessage) (blockRef, *Error) {
	if len(raw) == 0 || raw[0] != '"' {
		return blockRef{}, invalidParams(`block must be a hex quantity, "latest" or "earliest"`)
	}
	return readBlockRef(raw, balanceBlockParam)
}

// ethGetBalanceRequest is the params of eth_getBalance.
type ethGetBalanceRequest struct {
	address common.Address
	block   blockRef
}

func readEthGetBalanceRequest(params json.RawMessage) (req ethGetBalanceRequest, rpcErr *Error) {
	values, rpcErr := positional(params, 2, idxAddress, balanceBlockParam)
	if rpcErr != nil {
		return req, rpcErr
	}
	if req.address, rpcErr = readAddress(values[0], idxAddress); rpcErr != nil {
		return req, rpcErr
	}
	req.block, rpcErr = readBalanceBlock(values[1])
	return req, rpcErr
}

func (h *Handler) ethGetBalance(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	req, rpcErr := readEthGetBalanceRequest(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	balance, _, _, rpcErr := h.balanceAtBlock(ctx, req.address, req.block)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return SignedQuantity(balance), nil
}

// idxGetBalanceReq is the params of idx_getBalance.
type idxGetBalanceReq struct {
	Address json.RawMessage `json:"address"`
	Block   json.RawMessage `json:"block"`
}

func (h *Handler) idxGetBalance(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxGetBalanceReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return nil, rpcErr
	}
	ref := blockRef{latest: true}
	if raw := Given(req.Block); raw != nil {
		if ref, rpcErr = readBalanceBlock(raw); rpcErr != nil {
			return nil, rpcErr
		}
	}
	balance, height, hash, rpcErr := h.balanceAtBlock(ctx, addr, ref)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return idxBalance{Address: LowerAddress(addr), Balance: SignedQuantity(balance),
		BlockNumber: Quantity(height), BlockHash: hash.Hex()}, nil
}

// balanceAtBlock returns the balance of addr after the block ref names, with
// the height and hash of that block. Both balance methods answer through it. A
// store without snapshots can be written to while it is read: an answer is
// taken only when the block is the same before and after, and, for the latest
// block, when it is still the latest. In execution mode the reads are of one
// query snapshot.
func (h *Handler) balanceAtBlock(ctx context.Context, addr common.Address, ref blockRef) (*big.Int, uint64, common.Hash, *Error) {
	var none common.Hash
	if executionMode(h.storage) {
		height, rpcErr := h.balanceHeight(ctx, ref)
		if rpcErr != nil {
			return nil, 0, none, rpcErr
		}
		balance, rpcErr := h.executionBalanceAt(ctx, addr, height)
		if rpcErr != nil {
			return nil, 0, none, rpcErr
		}
		hash, rpcErr := h.balanceBlockHash(ctx, height)
		return balance, height, hash, rpcErr
	}
	var height uint64
	for range readAttempts {
		// latest is resolved again on a retry, so it stays the block that is
		// read without its height.
		var rpcErr *Error
		if height, rpcErr = h.balanceHeight(ctx, ref); rpcErr != nil {
			return nil, 0, none, rpcErr
		}
		before, rpcErr := h.balanceBlockHash(ctx, height)
		if rpcErr != nil {
			return nil, 0, none, rpcErr
		}
		latest, rpcErr := h.latestIndexed(ctx)
		if rpcErr != nil {
			return nil, 0, none, rpcErr
		}
		balance, balanceErr := h.balanceAt(ctx, addr, height, latest)
		after, rpcErr := h.balanceBlockHash(ctx, height)
		if rpcErr != nil {
			return nil, 0, none, rpcErr
		}
		if before != after {
			continue
		}
		if height == latest {
			now, rpcErr := h.latestIndexed(ctx)
			if rpcErr != nil {
				return nil, 0, none, rpcErr
			}
			if now != latest {
				continue
			}
		}
		return balance, height, after, balanceErr
	}
	return nil, 0, none, h.balanceFailure(ctx, errBlockMoved, zap.Uint64("block", height))
}

func (h *Handler) balanceBlockHash(ctx context.Context, height uint64) (common.Hash, *Error) {
	block, err := h.storage.GetBlock(ctx, height)
	if errors.Is(err, port.ErrNotFound) {
		return common.Hash{}, blockNotFound()
	}
	if err != nil {
		return common.Hash{}, h.balanceFailure(ctx, err, zap.Uint64("block", height))
	}
	return block.Hash, nil
}

// balanceHeight resolves ref to a number, once: 0 is block 0 and not the
// latest block, as it is to the balance reads of the stores.
func (h *Handler) balanceHeight(ctx context.Context, ref blockRef) (uint64, *Error) {
	if !ref.latest {
		return ref.number, nil
	}
	if executionMode(h.storage) {
		_, control, rpcErr := h.executionBalances(ctx)
		return control.Visible.Height, rpcErr
	}
	return h.latestIndexed(ctx)
}

func (h *Handler) latestIndexed(ctx context.Context) (uint64, *Error) {
	height, err := h.storage.GetLatestHeight(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return 0, blockNotFound()
	}
	if err != nil {
		return 0, h.balanceFailure(ctx, err)
	}
	return height, nil
}

// storedUpTo refuses a height that is above latest or has no block.
func (h *Handler) storedUpTo(ctx context.Context, height, latest uint64) *Error {
	if height > latest {
		return blockNotFound()
	}
	stored, err := h.storage.HasBlock(ctx, height)
	if err != nil {
		return h.balanceFailure(ctx, err, zap.Uint64("block", height))
	}
	if !stored {
		return blockNotFound()
	}
	return nil
}

// balanceAt returns the balance of addr after block height, which has been read
// and is not above latest unless the store holds blocks above it.
func (h *Handler) balanceAt(ctx context.Context, addr common.Address, height, latest uint64) (*big.Int, *Error) {
	if height > latest {
		return nil, blockNotFound()
	}
	if rpcErr := RequireFeature(ctx, MethodDeps{Storage: h.storage, Logger: h.logger}, balanceFeature); rpcErr != nil {
		return nil, rpcErr
	}
	return h.recordedBalanceAt(ctx, addr, height, latest)
}

// recordedBalanceAt answers from the records of balance.native. An account
// without one has no stored balance. The first record of an account holds what
// was read before its first change, so it answers every earlier block.
//
// A store reads a height of 0 as the latest block, and that read is the one
// that does not cost every record of the account up to the height: the latest
// block is read so, and balanceAtBlock checks that it stayed the latest.
func (h *Handler) recordedBalanceAt(ctx context.Context, addr common.Address, height, latest uint64) (*big.Int, *Error) {
	readAt := height
	if height == latest {
		readAt = 0
	}
	for range readAttempts {
		first, rpcErr := h.firstBalance(ctx, addr)
		if rpcErr != nil {
			return nil, rpcErr
		}
		switch {
		case first == nil:
			return nil, balanceNotAvailable()
		case height < first.BlockNumber:
			return first.Balance, nil
		case height == 0 && latest != 0:
			return h.lastBalanceOfBlockZero(ctx, addr, first.Balance)
		}
		balance, err := h.storage.GetAddressBalance(ctx, addr, readAt)
		if err != nil {
			return nil, h.balanceFailure(ctx, err, zap.Stringer("address", addr))
		}
		// A rollback that removed the records in between would have left the
		// read to the genesis lookup of the store: read the first one again.
		again, rpcErr := h.firstBalance(ctx, addr)
		if rpcErr != nil {
			return nil, rpcErr
		}
		if sameSnapshot(first, again) {
			return balance, nil
		}
	}
	return nil, h.balanceFailure(ctx, &port.StoreError{Cause: errors.New("the balance records changed while they were read")}, zap.Stringer("address", addr))
}

func (h *Handler) balanceFailure(ctx context.Context, err error, fields ...zap.Field) *Error {
	const message = msgBalanceFailed
	return InternalFailure(ctx, h.logger, message, err, fields...)
}

// firstBalance returns the first balance record of addr, nil when it has none.
func (h *Handler) firstBalance(ctx context.Context, addr common.Address) (*port.BalanceSnapshot, *Error) {
	records, _, err := h.storage.GetBalanceHistory(ctx, addr, 0, math.MaxUint64, port.FirstPage(1))
	if err != nil {
		return nil, h.balanceFailure(ctx, err, zap.Stringer("address", addr))
	}
	if len(records) == 0 {
		return nil, nil
	}
	if records[0].Balance == nil || records[0].Delta == nil {
		return nil, h.balanceFailure(ctx, errors.New("a balance snapshot has no value"), zap.Stringer("address", addr))
	}
	return &records[0], nil
}

func sameSnapshot(a, b *port.BalanceSnapshot) bool {
	return b != nil && a.BlockNumber == b.BlockNumber && a.TxHash == b.TxHash &&
		a.Balance.Cmp(b.Balance) == 0 && a.Delta.Cmp(b.Delta) == 0
}

// lastBalanceOfBlockZero follows the records of block 0 to the last one.
func (h *Handler) lastBalanceOfBlockZero(ctx context.Context, addr common.Address, balance *big.Int) (*big.Int, *Error) {
	page := port.FirstPage(blockZeroPage)
	for {
		records, next, err := h.storage.GetBalanceHistory(ctx, addr, 0, 0, page)
		if err != nil {
			return nil, h.balanceFailure(ctx, err, zap.Stringer("address", addr))
		}
		if len(records) > 0 {
			balance = records[len(records)-1].Balance
		}
		if next == "" {
			return balance, nil
		}
		page.After = next
	}
}

// executionAccounts is what a store in execution mode reads a balance with.
type executionAccounts interface {
	ExecutionStatus(context.Context) (port.ExecutionControl, error)
	ExecutionAccountAt(context.Context, execwire.Address, uint64) (execwire.Account, error)
}

// executionBalances returns the accounts of the execution state and what the
// store publishes of it. The dispatcher runs the method in a query snapshot,
// so both are of one view.
func (h *Handler) executionBalances(ctx context.Context) (executionAccounts, port.ExecutionControl, *Error) {
	store, ok := h.storage.(executionAccounts)
	if !ok {
		return nil, port.ExecutionControl{}, IndexIncompleteError(executionStateFeature)
	}
	control, err := store.ExecutionStatus(ctx)
	switch {
	case err != nil:
	case control.Maintenance:
		err = port.ErrExecutionMaintenance
	case control.Rewinding || control.ReorgPending:
		err = port.ErrExecutionRewinding
	case !control.BaselineReady:
		err = port.ErrExecutionCoverage
	}
	if err != nil {
		const message = msgBalanceFailed
		return nil, control, h.executionReadFailure(ctx, message, err)
	}
	return store, control, nil
}

// executionBalanceAt answers from the execution state, which begins at its
// anchor and does not bound the height it is asked for.
func (h *Handler) executionBalanceAt(ctx context.Context, addr common.Address, height uint64) (*big.Int, *Error) {
	store, control, rpcErr := h.executionBalances(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if rpcErr := h.storedUpTo(ctx, height, control.Visible.Height); rpcErr != nil {
		return nil, rpcErr
	}
	if height < control.Anchor.Height {
		return nil, balanceNotAvailable()
	}
	account, err := store.ExecutionAccountAt(ctx, execwire.Address(addr), height)
	// The state is partial and holds nothing of the account.
	if errors.Is(err, port.ErrExecutionCoverage) {
		return nil, balanceNotAvailable()
	}
	if err != nil {
		const message = msgBalanceFailed
		return nil, h.executionReadFailure(ctx, message, err)
	}
	return new(big.Int).SetBytes(account.Balance[:]), nil
}

// balanceErrors are the answers of the balance methods of their own.
func balanceErrors() []ErrorDescriptor {
	return []ErrorDescriptor{
		{Code: BlockNotFound, Message: msgBlockNotFound},
		{Code: BalanceNotAvailable, Message: msgBalanceNotAvailable},
		{Code: IndexIncomplete, Message: indexIncompleteMessage},
		{Code: SnapshotUnavailable, Message: "query snapshot unavailable"},
	}
}

// balanceBlockDescription names the forms of the block of a balance.
const balanceBlockDescription = `a block number as a hex quantity, "latest" (the latest indexed block) or "earliest" (block 0)`

// balanceSpecs describes eth_getBalance, which every protocol serves like the
// other standard methods, and idx_getBalance.
func balanceSpecs() []Spec {
	address := patterned(described(required(idxAddress, ParamAddress), "the address"), patternAddress)
	block := func(p ParamDescriptor) ParamDescriptor {
		return described(patterned(p, patternBlockTag), balanceBlockDescription)
	}
	optionalBlock := block(optional(balanceBlockParam, ParamString))
	optionalBlock.Nullable = true
	answer := objectResult(
		always("address", addressResult),
		always("balance", quantityResult),
		always("blockNumber", quantityResult),
		always("blockHash", hashResult),
	)
	return []Spec{
		{Name: methodEthGetBalance, Summary: "Returns the balance of an account after a block as a hex quantity. " + balanceDescription,
			Params:         []ParamDescriptor{address, block(required(balanceBlockParam, ParamString))},
			ParamStructure: ParamsByPosition, Errors: balanceErrors(), Result: &quantityResult,
			Access: AccessRead, Protocols: Protocols(), builtin: (*Handler).ethGetBalance},
		{Name: methodIdxGetBalance, Summary: "Returns the balance of an account after a block, and that block. " + balanceDescription,
			Params:         []ParamDescriptor{address, optionalBlock},
			ParamStructure: ParamsByName, Errors: balanceErrors(), Result: &answer,
			Access: AccessRead, Protocols: []Protocol{ProtocolV2}, builtin: (*Handler).idxGetBalance},
	}
}
