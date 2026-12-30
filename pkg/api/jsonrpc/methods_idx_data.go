package jsonrpc

// The idx_* methods about the indexed data: blocks by time, balances,
// contracts and the transaction count.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The names of the methods of this file.
const (
	methodIdxCountTransactions  = "idx_countTransactions"
	methodIdxListBlocks         = "idx_listBlocks"
	methodIdxListBalanceHistory = "idx_listBalanceHistory"
	methodIdxGetContractCreate  = "idx_getContractCreation"
	methodIdxListContracts      = "idx_listContracts"
)

// The names of their params.
const (
	idxFromTimestamp = "fromTimestamp"
	idxToTimestamp   = "toTimestamp"
	idxFromBlock     = "fromBlock"
	idxToBlock       = "toBlock"
	idxCreator       = "creator"
)

// The names data.feature of IndexIncomplete gives to what an answer lacks.
const (
	// balanceFeature is the feature that writes the balance history
	// (internal/features/balance), which the API does not link.
	balanceFeature = "balance.native"
	// timeIndexFeature is the index of blocks by time. No feature writes it:
	// blocks stored before it existed are not in it until a reindex.
	timeIndexFeature = "time.index"
)

// idxBalanceEntry is one element of idx_listBalanceHistory.
type idxBalanceEntry struct {
	BlockNumber     string  `json:"blockNumber"`
	Balance         string  `json:"balance"`
	Delta           string  `json:"delta"`
	TransactionHash *string `json:"transactionHash"` // null for a change no transaction made
}

// idxContract is a contract creation.
type idxContract struct {
	ContractAddress string `json:"contractAddress"`
	Creator         string `json:"creator"`
	TransactionHash string `json:"transactionHash"`
	BlockNumber     string `json:"blockNumber"`
	Timestamp       string `json:"timestamp"`
	InitCodeSize    string `json:"initCodeSize"`
}

func contractOf(c *port.ContractCreation) idxContract {
	return idxContract{
		ContractAddress: LowerAddress(c.ContractAddress),
		Creator:         LowerAddress(c.Creator),
		TransactionHash: c.TransactionHash.Hex(),
		BlockNumber:     Quantity(c.BlockNumber),
		Timestamp:       Quantity(c.Timestamp),
		// The store's BytecodeSize is the length of the creation input.
		InitCodeSize: Quantity(uint64(max(c.BytecodeSize, 0))),
	}
}

// listKey names one list: its method and the params that select its elements.
// A store takes the cursor of another range and then skips without saying so,
// so a cursor of these lists begins with the key of the list it was made for.
func listKey(method string, params ...any) string {
	sum := sha256.Sum256(fmt.Append(nil, append([]any{method}, params...)...))
	return hex.EncodeToString(sum[:8]) + "."
}

// bindCursor marks the cursor of a store with its list; the last page has none.
func bindCursor(list, cursor string) string {
	if cursor == "" {
		return ""
	}
	return list + cursor
}

// openCursor leaves in page the cursor of the store, refusing one that is not
// of list.
func openCursor(page *port.Page, list string) *Error {
	if page.After == "" {
		return nil
	}
	cursor, ok := strings.CutPrefix(page.After, list)
	if !ok || cursor == "" {
		return InvalidCursorError()
	}
	page.After = cursor
	return nil
}

// listResult is the answer of a list: its items under member, and the cursor
// of the next page, null on the last.
func listResult[T any](member string, items []T, next string) map[string]any {
	if items == nil {
		items = []T{}
	}
	out := map[string]any{member: items, "nextCursor": nil}
	if next != "" {
		out["nextCursor"] = next
	}
	return out
}

// listSchema describes what listResult writes.
func listSchema(member string, item ResultSchema) ResultSchema {
	return objectResult(
		always(member, arrayResult(item)),
		told(always("nextCursor", nullableResult(stringResult(""))), "the after of the next page, null on the last page"),
	)
}

// pageParamsV2 are the after and limit of a list of version 2; what names the
// elements.
func pageParamsV2(what string) []ParamDescriptor {
	after := described(optional(paramAfter, ParamString), "the nextCursor of the previous page; leave it out for the first page")
	after.Nullable = true
	limit := described(optional(paramLimit, ParamInteger),
		fmt.Sprintf("how many %s a page holds; %d when left out", what, defaultPageLimit))
	limit.Minimum, limit.Maximum, limit.Nullable = bound(1), bound(maxPageLimit), true
	return []ParamDescriptor{after, limit}
}

// quantityParam describes a param that is a hex quantity.
func quantityParam(name string, isRequired bool, text string) ParamDescriptor {
	p := patterned(described(optional(name, ParamString), text), patternQuantity)
	p.Required, p.Nullable = isRequired, !isRequired
	return p
}

// idxDataSpecs describes the methods of this file.
func idxDataSpecs() []Spec {
	v2 := []Protocol{ProtocolV2}
	address := patterned(described(required(idxAddress, ParamAddress), "the address"), patternAddress)
	incomplete := []ErrorDescriptor{{Code: IndexIncomplete, Message: indexIncompleteMessage}}
	blocks := listSchema("blocks", refResult(shapeBlock))
	history := listSchema("entries", objectResult(
		always("blockNumber", quantityResult),
		always("balance", quantityResult),
		told(always("delta", stringResult(ResultPatternSignedQuantity)), "the change, negative when the balance fell"),
		told(always("transactionHash", nullableResult(hashResult)), "null for a change no transaction made"),
	))
	creation := nullableResult(refResult(shapeContractCreation))
	contracts := listSchema("contracts", refResult(shapeContractCreation))
	creator := patterned(described(required(idxCreator, ParamAddress), "the account that created the contracts"), patternAddress)
	return []Spec{
		// PostgreSQL in execution mode counts the rows, so a call takes a
		// statistic slot.
		{Name: methodIdxCountTransactions, Summary: "Returns how many transactions are indexed, a hex quantity.",
			ParamStructure: ParamsNone, Access: AccessRead, Statistic: true, Protocols: v2,
			Errors:  []ErrorDescriptor{{Code: ServerBusy, Message: "too many statistic queries are running; retry later"}},
			builtin: (*Handler).idxCountTransactions, Result: &quantityResult},
		{Name: methodIdxListBlocks,
			Summary: "Returns one page of the blocks of a time range, both ends included, oldest first, with transaction hashes.",
			Params: append([]ParamDescriptor{
				quantityParam(idxFromTimestamp, true, "the first time of the range in seconds, a hex quantity"),
				quantityParam(idxToTimestamp, true, "the last time of the range in seconds, a hex quantity, not before fromTimestamp"),
			}, pageParamsV2("blocks")...),
			Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListBlocks, Result: &blocks},
		{Name: methodIdxListBalanceHistory,
			Summary: "Returns one page of the changes of an address's native balance in a block range, in the order they were recorded.",
			Params: append([]ParamDescriptor{
				address,
				quantityParam(idxFromBlock, false, "the first block of the range, a hex quantity; left out, the first indexed block"),
				quantityParam(idxToBlock, false, "the last block of the range, a hex quantity; left out, the last indexed block"),
			}, pageParamsV2("entries")...),
			Errors:         append([]ErrorDescriptor{{Code: SnapshotUnavailable, Message: snapshotUnavailableMessage}}, incomplete...),
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListBalanceHistory, Result: &history},
		{Name: methodIdxGetContractCreate, Summary: "Returns how a contract was created, or null when the address is not one the index saw created.",
			Params: []ParamDescriptor{address}, Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetContractCreation, Result: &creation},
		{Name: methodIdxListContracts,
			Summary: "Returns one page of the contracts an account created, in the order of their creation blocks, oldest first.",
			Params:  append([]ParamDescriptor{creator}, pageParamsV2("contracts")...),
			Errors:  incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListContracts, Result: &contracts},
	}
}

func (h *Handler) idxCountTransactions(ctx context.Context, _ json.RawMessage) (interface{}, *Error) {
	count, err := h.storage.GetTransactionCount(ctx)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to count the transactions", err)
	}
	return Quantity(count), nil
}

// idxListBlocksReq is the params of idx_listBlocks.
type idxListBlocksReq struct {
	FromTimestamp json.RawMessage `json:"fromTimestamp"`
	ToTimestamp   json.RawMessage `json:"toTimestamp"`
	After         json.RawMessage `json:"after"`
	Limit         json.RawMessage `json:"limit"`
}

func (h *Handler) idxListBlocks(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxListBlocksReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	from, rpcErr := ReadQuantity(req.FromTimestamp, idxFromTimestamp)
	if rpcErr != nil {
		return nil, rpcErr
	}
	to, rpcErr := ReadQuantity(req.ToTimestamp, idxToTimestamp)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if from > to {
		return nil, invalidParams("fromTimestamp is after toTimestamp")
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	list := listKey(methodIdxListBlocks, from, to)
	if rpcErr := openCursor(&page, list); rpcErr != nil {
		return nil, rpcErr
	}
	if rpcErr := h.completeTimeIndex(ctx, from); rpcErr != nil {
		return nil, rpcErr
	}
	blocks, next, err := h.storage.GetBlocksByTimeRange(ctx, from, to, page)
	if errors.Is(err, port.ErrInvalidCursor) {
		return nil, InvalidCursorError()
	}
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to list blocks", err)
	}
	items := make([]json.RawMessage, len(blocks))
	for i, block := range blocks {
		if items[i], err = jsonv2.Block(block, jsonv2.BlockOptions{}); err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to encode block", err,
				zap.Uint64("block", block.Number))
		}
	}
	return listResult("blocks", items, bindCursor(list, next)), nil
}

// completeTimeIndex refuses a range that may hold blocks the time index does
// not: a Pebble database of an earlier release has no entry for the blocks it
// stored before the index existed, which are its lowest. Such a store tells
// its first block (port.FirstBlockReader); a range that starts before the
// first block of the index is then refused.
func (h *Handler) completeTimeIndex(ctx context.Context, from uint64) *Error {
	const message = "failed to check the time index"
	store, ok := h.storage.(port.FirstBlockReader)
	if !ok {
		return nil
	}
	height, err := store.FirstBlockHeight(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return nil
	}
	if err != nil {
		return InternalFailure(ctx, h.logger, message, err)
	}
	first, err := h.storage.GetBlock(ctx, height)
	if err != nil {
		return InternalFailure(ctx, h.logger, message, err)
	}
	at, _, err := h.storage.GetBlocksByTimeRange(ctx, first.Time, first.Time, port.FirstPage(1))
	if err != nil {
		return InternalFailure(ctx, h.logger, message, err)
	}
	if len(at) > 0 && at[0].Number == height {
		return nil
	}
	indexed, err := h.storage.GetBlockByTimestamp(ctx, 0)
	if errors.Is(err, port.ErrNotFound) {
		return IndexIncompleteError(timeIndexFeature)
	}
	if err != nil {
		return InternalFailure(ctx, h.logger, message, err)
	}
	if from > indexed.Time {
		return nil
	}
	// Several blocks can have one timestamp: the first second of the index is
	// whole only when the block below its first one is older.
	if from == indexed.Time && indexed.Number > 0 {
		below, err := h.storage.GetBlock(ctx, indexed.Number-1)
		switch {
		case errors.Is(err, port.ErrNotFound):
		case err != nil:
			return InternalFailure(ctx, h.logger, message, err)
		case below.Time < from:
			return nil
		}
	}
	return IndexIncompleteError(timeIndexFeature)
}

// idxListBalanceHistoryReq is the params of idx_listBalanceHistory.
type idxListBalanceHistoryReq struct {
	Address   json.RawMessage `json:"address"`
	FromBlock json.RawMessage `json:"fromBlock"`
	ToBlock   json.RawMessage `json:"toBlock"`
	After     json.RawMessage `json:"after"`
	Limit     json.RawMessage `json:"limit"`
}

// optionalQuantity reads a hex quantity that may be left out, and fallback
// then.
func optionalQuantity(raw json.RawMessage, name string, fallback uint64) (uint64, *Error) {
	if Given(raw) == nil {
		return fallback, nil
	}
	return ReadQuantity(raw, name)
}

func (h *Handler) idxListBalanceHistory(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxListBalanceHistoryReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return nil, rpcErr
	}
	from, rpcErr := optionalQuantity(req.FromBlock, idxFromBlock, 0)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// Not the latest height: a cursor stays good while blocks are added.
	to, rpcErr := optionalQuantity(req.ToBlock, idxToBlock, math.MaxUint64)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if from > to {
		return nil, invalidParams("fromBlock is after toBlock")
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// The range as asked, before the anchor of the execution state.
	list := listKey(methodIdxListBalanceHistory, addr, from, to)
	if rpcErr := openCursor(&page, list); rpcErr != nil {
		return nil, rpcErr
	}
	if from, rpcErr = h.balanceHistoryStart(ctx, from, Given(req.FromBlock) != nil); rpcErr != nil {
		return nil, rpcErr
	}
	if from > to {
		return nil, IndexIncompleteError(executionStateFeature)
	}
	snapshots, next, err := h.storage.GetBalanceHistory(ctx, addr, from, to, page)
	if errors.Is(err, port.ErrInvalidCursor) {
		return nil, InvalidCursorError()
	}
	if err != nil {
		return nil, h.executionReadFailure(ctx, "failed to list the balance history", err)
	}
	entries := make([]idxBalanceEntry, len(snapshots))
	for i, s := range snapshots {
		if s.Balance == nil || s.Delta == nil {
			return nil, InternalFailure(ctx, h.logger, "failed to list the balance history",
				errors.New("a balance snapshot has no value"), zap.Stringer("address", addr))
		}
		entries[i] = balanceEntry(s.BlockNumber, s.Balance, s.Delta, s.TxHash)
	}
	return listResult("entries", entries, bindCursor(list, next)), nil
}

func balanceEntry(block uint64, balance, delta *big.Int, tx common.Hash) idxBalanceEntry {
	out := idxBalanceEntry{BlockNumber: Quantity(block), Balance: SignedQuantity(balance), Delta: SignedQuantity(delta)}
	if tx != (common.Hash{}) {
		hash := tx.Hex()
		out.TransactionHash = &hash
	}
	return out
}

// balanceHistoryStart returns where the history is read from. In execution
// mode the balances come from the execution state, which begins at its anchor;
// otherwise balance.native writes them and must be complete.
func (h *Handler) balanceHistoryStart(ctx context.Context, from uint64, given bool) (uint64, *Error) {
	if !executionMode(h.storage) {
		return from, RequireFeature(ctx, MethodDeps{Storage: h.storage, Logger: h.logger}, balanceFeature)
	}
	store, ok := h.storage.(interface {
		ExecutionStatus(ctx context.Context) (port.ExecutionControl, error)
	})
	if given || !ok {
		return from, nil
	}
	control, err := store.ExecutionStatus(ctx)
	if err != nil {
		return 0, h.executionReadFailure(ctx, "failed to list the balance history", err)
	}
	return control.Anchor.Height, nil
}

// contractIndex reads the contract records of the address index when address.index
// covers every indexed block.
func (h *Handler) contractIndex(ctx context.Context) (port.AddressIndexReader, *Error) {
	index, ok := h.storage.(port.AddressIndexReader)
	if !ok {
		return nil, IndexIncompleteError(addressIndexFeature)
	}
	return index, RequireFeature(ctx, MethodDeps{Storage: h.storage, Logger: h.logger}, addressIndexFeature)
}

// idxAddressReq is the params of idx_getContractCreation.
type idxAddressReq struct {
	Address json.RawMessage `json:"address"`
}

func (h *Handler) idxGetContractCreation(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxAddressReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return nil, rpcErr
	}
	index, rpcErr := h.contractIndex(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	creation, err := index.GetContractCreation(ctx, addr)
	if errors.Is(err, port.ErrNotFound) {
		return nullResult(), nil
	}
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to get the contract creation", err,
			zap.Stringer("address", addr))
	}
	return contractOf(creation), nil
}

// idxListContractsReq is the params of idx_listContracts.
type idxListContractsReq struct {
	Creator json.RawMessage `json:"creator"`
	After   json.RawMessage `json:"after"`
	Limit   json.RawMessage `json:"limit"`
}

func (h *Handler) idxListContracts(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxListContractsReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	creator, rpcErr := ReadAddress(req.Creator, idxCreator)
	if rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	list := listKey(methodIdxListContracts, creator)
	if rpcErr := openCursor(&page, list); rpcErr != nil {
		return nil, rpcErr
	}
	index, rpcErr := h.contractIndex(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// A store without snapshots can roll a block back between the reads of
	// the list and of a record: read the page again.
	var cause error
	for range readAttempts {
		addrs, next, err := index.GetContractsByCreator(ctx, creator, page)
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, InvalidCursorError()
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to list contracts", err,
				zap.Stringer("creator", creator))
		}
		items, err := readContracts(ctx, index, addrs)
		if errors.Is(err, port.ErrNotFound) {
			cause = err
			continue
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to list contracts", err,
				zap.Stringer("creator", creator))
		}
		return listResult("contracts", items, bindCursor(list, next)), nil
	}
	return nil, InternalFailure(ctx, h.logger, "failed to list contracts", cause,
		zap.Stringer("creator", creator))
}

// readContracts reads the record of every address; none is left out.
func readContracts(ctx context.Context, index port.AddressIndexReader, addrs []common.Address) ([]idxContract, error) {
	out := make([]idxContract, len(addrs))
	for i, addr := range addrs {
		creation, err := index.GetContractCreation(ctx, addr)
		if err != nil {
			return nil, fmt.Errorf("contract %s: %w", addr, err)
		}
		out[i] = contractOf(creation)
	}
	return out, nil
}
