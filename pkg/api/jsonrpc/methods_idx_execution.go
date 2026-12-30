package jsonrpc

// The idx_* methods that answer from execution data: the collected call
// frames and the execution state, which only a store in execution mode holds.

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/internal/api/executioncalls"
	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The names of the methods of this file.
const (
	methodIdxListInternal        = "idx_listInternalTransactions"
	methodIdxListExecutionCalls  = "idx_listExecutionCalls"
	methodIdxGetExecutionAccount = "idx_getExecutionAccount"
	methodIdxGetExecutionStorage = "idx_getExecutionStorage"
	methodIdxGetExecutionCode    = "idx_getExecutionCode"
)

// The names of their params.
const (
	idxTxHash = "txHash"
	idxSlot   = "slot"
)

const (
	// executionStateFeature is what data.feature of IndexIncomplete names
	// when the execution state does not cover what is asked. No feature of
	// the configuration writes it.
	executionStateFeature = "execution.state"

	snapshotUnavailableMessage = "query snapshot unavailable"
	callsNotCollected          = "execution_calls_not_collected"
	callCursorStale            = "execution_call_cursor_stale"
)

// executionMode reports whether the store answers from execution data.
func executionMode(store any) bool {
	policy, ok := store.(port.ExecutionSnapshotPolicy)
	return ok && policy.ExecutionSnapshotsEnabled()
}

// notCollectedError is the answer of a method that needs execution data the
// store does not collect.
func notCollectedError() *Error {
	e := &executioncalls.ContractError{Code: callsNotCollected}
	return NewError(ExecutionCallsNotCollected, e.Code, e.Extensions())
}

// executionReadFailure answers a failed read of execution data.
func (h *Handler) executionReadFailure(ctx context.Context, message string, err error) *Error {
	switch {
	case errors.Is(err, port.ErrExecutionCoverage):
		logFailure(ctx, h.logger, message, err)
		return IndexIncompleteError(executionStateFeature)
	case errors.Is(err, port.ErrExecutionRewinding), errors.Is(err, port.ErrExecutionMaintenance),
		errors.Is(err, port.ErrExecutionUninitialized):
		logFailure(ctx, h.logger, message, err)
		return NewError(SnapshotUnavailable, "query snapshot unavailable", map[string]interface{}{
			"retryable": errors.Is(err, port.ErrExecutionRewinding), "reason": publicerror.Text(err)})
	}
	return InternalFailure(ctx, h.logger, message, err)
}

// idxFrame is a call frame, as the lists of calls of version 2 write it. The
// members of the transaction and block are left out of a list of one
// transaction.
type idxFrame struct {
	BlockNumber      *string `json:"blockNumber,omitempty"`
	TransactionHash  *string `json:"transactionHash,omitempty"`
	Index            string  `json:"index"`
	Parent           *string `json:"parent"`
	Depth            string  `json:"depth"`
	Type             string  `json:"type"`
	From             string  `json:"from"`
	To               *string `json:"to"`
	Value            *string `json:"value"`
	Gas              string  `json:"gas"`
	GasUsed          string  `json:"gasUsed"`
	Input            string  `json:"input"`
	Output           string  `json:"output"`
	Error            *string `json:"error"`
	Reverted         bool    `json:"reverted"`
	AncestorReverted bool    `json:"ancestorReverted"`
}

func callOf(f port.ExecutionCall) idxFrame {
	out := idxFrame{
		Index:            Quantity(uint64(f.Ordinal)),
		Depth:            Quantity(uint64(len(f.Path))),
		Type:             f.Type,
		From:             LowerAddress(common.Address(f.From)),
		Gas:              Quantity(f.Gas),
		GasUsed:          Quantity(f.GasUsed),
		Input:            hexutil.Encode(f.Input),
		Output:           hexutil.Encode(f.Output),
		Reverted:         f.Reverted,
		AncestorReverted: f.AncestorReverted,
	}
	if f.Parent >= 0 {
		parent := Quantity(uint64(f.Parent))
		out.Parent = &parent
	}
	if f.To != nil {
		to := LowerAddress(common.Address(*f.To))
		out.To = &to
	}
	if f.Value != nil {
		value := SignedQuantity(new(big.Int).SetBytes(f.Value[:]))
		out.Value = &value
	}
	if f.Error != "" {
		out.Error = &f.Error
	}
	return out
}

// callMembers describes what callOf writes.
func callMembers(first ...shapeMember) ResultSchema {
	return objectResult(append(first,
		told(always("index", quantityResult), "the place of the frame among the calls of its block"),
		told(always("parent", nullableResult(quantityResult)), "the index of the calling frame, null for the call of the transaction"),
		always("depth", quantityResult),
		always("type", stringResult("")),
		always("from", addressResult),
		told(always("to", nullableResult(addressResult)), "null for a creation that made no contract"),
		told(always("value", nullableResult(quantityResult)), "null for a frame that carries no value"),
		always("gas", quantityResult),
		always("gasUsed", quantityResult),
		always("input", dataResult),
		always("output", dataResult),
		told(always("error", nullableResult(stringResult(""))), "why the frame failed, null when it did not"),
		always("reverted", booleanResult),
		always("ancestorReverted", booleanResult),
	)...)
}

// The cursor of idx_listInternalTransactions: the transaction, the epoch and
// block hash the frame reader asks the next pages to repeat, and the frame to
// continue at.
const internalCursorSize = common.HashLength + 8 + common.HashLength + 4

func encodeInternalCursor(tx common.Hash, epoch uint64, block execwire.Hash, after uint32) string {
	raw := make([]byte, 0, internalCursorSize)
	raw = append(raw, tx[:]...)
	raw = binary.BigEndian.AppendUint64(raw, epoch)
	raw = append(raw, block[:]...)
	raw = binary.BigEndian.AppendUint32(raw, after)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// pinInternalCursor sets the page of query the cursor of tx continues at.
func pinInternalCursor(cursor string, tx common.Hash, query *port.ExecutionCallQuery) bool {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(raw) != internalCursorSize || common.BytesToHash(raw[:common.HashLength]) != tx {
		return false
	}
	raw = raw[common.HashLength:]
	query.Epoch = binary.BigEndian.Uint64(raw)
	raw = raw[8:]
	copy(query.Hash[:], raw)
	query.After = binary.BigEndian.Uint32(raw[common.HashLength:])
	return query.Epoch != 0 && query.Hash != (execwire.Hash{}) && query.After != 0 && query.After <= execwire.MaxCallFrames
}

// idxListInternalReq is the params of idx_listInternalTransactions.
type idxListInternalReq struct {
	TxHash json.RawMessage `json:"txHash"`
	After  json.RawMessage `json:"after"`
	Limit  json.RawMessage `json:"limit"`
}

func (h *Handler) idxListInternalTransactions(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	const message = "failed to list internal transactions"
	var req idxListInternalReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	tx, rpcErr := ReadHash(req.TxHash, idxTxHash)
	if rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	hash := execwire.Hash(tx)
	query := port.ExecutionCallQuery{Transaction: &hash, InternalOnly: true, Limit: uint32(page.Limit)}
	if page.After != "" && !pinInternalCursor(page.After, tx, &query) {
		return nil, InvalidCursorError()
	}
	if _, _, err := h.storage.GetTransaction(ctx, tx); errors.Is(err, port.ErrNotFound) {
		return nullResult(), nil
	} else if err != nil {
		return nil, InternalFailure(ctx, h.logger, message, err, zap.Stringer("hash", tx))
	}
	reader, ok := executioncalls.InternalReader(h.storage)
	if !ok {
		return nil, notCollectedError()
	}
	frames, err := reader.ExecutionCalls(ctx, query)
	switch {
	case errors.Is(err, port.ErrNotFound): // the calls of its block are not stored
		return nil, notCollectedError()
	case errors.Is(err, port.ErrExecutionStale):
		e := &executioncalls.ContractError{Code: callCursorStale}
		return nil, NewError(ExecutionCallCursorStale, e.Code, e.Extensions())
	case errors.Is(err, port.ErrExecutionConflict):
		// The check of a stored row: its text is not one for a client.
		return nil, h.executionReadFailure(ctx, message, &port.StoreError{Cause: err})
	case err != nil:
		return nil, h.executionReadFailure(ctx, message, err)
	}
	calls := make([]idxFrame, len(frames.Frames))
	for i, f := range frames.Frames {
		calls[i] = callOf(f)
	}
	next := ""
	if frames.Next != nil {
		next = encodeInternalCursor(tx, frames.Epoch, frames.Ref.Hash, *frames.Next)
	}
	return listResult("internalTransactions", calls, next), nil
}

// idxListExecutionCallsReq is the params of idx_listExecutionCalls.
type idxListExecutionCallsReq struct {
	Address   json.RawMessage `json:"address"`
	FromBlock json.RawMessage `json:"fromBlock"`
	ToBlock   json.RawMessage `json:"toBlock"`
	After     json.RawMessage `json:"after"`
	Limit     json.RawMessage `json:"limit"`
}

// executionCallsQuery reads the params of idx_listExecutionCalls.
func executionCallsQuery(params json.RawMessage) (port.ExecutionCallRangeQuery, *Error) {
	var (
		req   idxListExecutionCallsReq
		query port.ExecutionCallRangeQuery
	)
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return query, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return query, rpcErr
	}
	from, rpcErr := ReadQuantity(req.FromBlock, idxFromBlock)
	if rpcErr != nil {
		return query, rpcErr
	}
	to, rpcErr := ReadQuantity(req.ToBlock, idxToBlock)
	if rpcErr != nil {
		return query, rpcErr
	}
	switch {
	case from > to:
		return query, invalidParams("fromBlock is after toBlock")
	case to > math.MaxInt64:
		return query, invalidParams("toBlock is too large")
	case to-from >= port.MaxExecutionCallRange:
		return query, invalidParams("a range spans at most 128 blocks")
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return query, rpcErr
	}
	query = port.ExecutionCallRangeQuery{Address: execwire.Address(addr), FromBlock: from, ToBlock: to,
		Limit: uint32(page.Limit), Selection: "canonical", Cursor: page.After}
	// The rest of the query was checked above, so only the cursor is left.
	if query.Validate() != nil {
		return query, InvalidCursorError()
	}
	return query, nil
}

func (h *Handler) idxListExecutionCalls(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	query, rpcErr := executionCallsQuery(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	reader, ok := h.storage.(port.ExecutionCallRangeReader)
	if !ok || !executionMode(h.storage) {
		return nil, notCollectedError()
	}
	result, err := reader.ExecutionCallRange(ctx, query)
	if errors.Is(err, port.ErrInvalidData) && query.Cursor != "" {
		return nil, InvalidCursorError()
	}
	if err != nil {
		return nil, h.executionCallFailure(ctx, executioncalls.Error(err))
	}
	calls := make([]idxFrame, len(result.Calls))
	for i, item := range result.Calls {
		call := callOf(item.Call)
		block, tx := Quantity(item.Coverage.Height), common.Hash(item.Call.TransactionHash).Hex()
		call.BlockNumber, call.TransactionHash = &block, &tx
		calls[i] = call
	}
	return listResult("calls", calls, result.Next), nil
}

// executionPoint is the block a value of the execution state is read at.
type executionPoint struct {
	BlockNumber string `json:"blockNumber"`
	BlockHash   string `json:"blockHash"`
	StateRoot   string `json:"stateRoot"`
	Generation  string `json:"generation"`
}

func pointOf(p port.ExecutionStatePoint) executionPoint {
	return executionPoint{
		BlockNumber: Quantity(p.Ref.Height),
		BlockHash:   common.Hash(p.Ref.Hash).Hex(),
		StateRoot:   common.Hash(p.Root).Hex(),
		Generation:  Quantity(p.Ref.Generation),
	}
}

type idxAccount struct {
	Address     string `json:"address"`
	Exists      bool   `json:"exists"`
	Nonce       string `json:"nonce"`
	Balance     string `json:"balance"`
	Extra       string `json:"extra"`
	CodeHash    string `json:"codeHash"`
	StorageRoot string `json:"storageRoot"`
	executionPoint
}

type idxStorageSlot struct {
	Address string `json:"address"`
	Slot    string `json:"slot"`
	Value   string `json:"value"`
	executionPoint
}

type idxCode struct {
	Address string `json:"address"`
	Code    string `json:"code"`
	executionPoint
}

// stateMembers describes a value of the execution state: its own members and
// those of executionPoint.
func stateMembers(members ...shapeMember) ResultSchema {
	return objectResult(append(append([]shapeMember{always("address", addressResult)}, members...),
		always("blockNumber", quantityResult),
		always("blockHash", hashResult),
		always("stateRoot", hashResult),
		always("generation", quantityResult),
	)...)
}

// executionStateReader returns the reader of the execution state. A store
// outside execution mode has no state, which is the same answer as a state
// that does not cover what is asked.
func (h *Handler) executionStateReader() (port.ExecutionStateReader, *Error) {
	reader, ok := h.storage.(port.ExecutionStateReader)
	if !ok || !executionMode(h.storage) {
		return nil, IndexIncompleteError(executionStateFeature)
	}
	return reader, nil
}

// executionAccountParam reads the params of a method that takes an address
// and returns the reader of the state.
func (h *Handler) executionAccountParam(params json.RawMessage) (execwire.Address, port.ExecutionStateReader, *Error) {
	var req idxAddressReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return execwire.Address{}, nil, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return execwire.Address{}, nil, rpcErr
	}
	reader, rpcErr := h.executionStateReader()
	return execwire.Address(addr), reader, rpcErr
}

func (h *Handler) idxGetExecutionAccount(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	addr, reader, rpcErr := h.executionAccountParam(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	v, err := reader.VisibleExecutionAccount(ctx, addr)
	if err != nil {
		return nil, h.executionReadFailure(ctx, "execution state unavailable", err)
	}
	return idxAccount{
		Address:        LowerAddress(common.Address(addr)),
		Exists:         v.Account.Exists,
		Nonce:          Quantity(v.Account.Nonce),
		Balance:        SignedQuantity(new(big.Int).SetBytes(v.Account.Balance[:])),
		Extra:          Quantity(v.Account.Extra),
		CodeHash:       common.Hash(v.Account.CodeHash).Hex(),
		StorageRoot:    common.Hash(v.Account.StorageRoot).Hex(),
		executionPoint: pointOf(v.ExecutionStatePoint),
	}, nil
}

// idxExecutionStorageReq is the params of idx_getExecutionStorage.
type idxExecutionStorageReq struct {
	Address json.RawMessage `json:"address"`
	Slot    json.RawMessage `json:"slot"`
}

func (h *Handler) idxGetExecutionStorage(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxExecutionStorageReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return nil, rpcErr
	}
	slot, rpcErr := ReadHash(req.Slot, idxSlot)
	if rpcErr != nil {
		return nil, rpcErr
	}
	reader, rpcErr := h.executionStateReader()
	if rpcErr != nil {
		return nil, rpcErr
	}
	v, err := reader.VisibleExecutionStorage(ctx, execwire.Address(addr), execwire.Word(slot))
	if err != nil {
		return nil, h.executionReadFailure(ctx, "execution state unavailable", err)
	}
	return idxStorageSlot{
		Address:        LowerAddress(addr),
		Slot:           slot.Hex(),
		Value:          common.Hash(v.Value).Hex(),
		executionPoint: pointOf(v.ExecutionStatePoint),
	}, nil
}

func (h *Handler) idxGetExecutionCode(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	addr, reader, rpcErr := h.executionAccountParam(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	v, err := reader.VisibleExecutionCode(ctx, addr)
	if err != nil {
		return nil, h.executionReadFailure(ctx, "execution state unavailable", err)
	}
	return idxCode{
		Address:        LowerAddress(common.Address(addr)),
		Code:           hexutil.Encode(v.Code),
		executionPoint: pointOf(v.ExecutionStatePoint),
	}, nil
}

// idxExecutionSpecs describes the methods of this file.
func idxExecutionSpecs() []Spec {
	v2 := []Protocol{ProtocolV2}
	address := patterned(described(required(idxAddress, ParamAddress), "the address"), patternAddress)
	notCollected := ErrorDescriptor{Code: ExecutionCallsNotCollected, Message: callsNotCollected}
	rewinding := ErrorDescriptor{Code: SnapshotUnavailable, Message: snapshotUnavailableMessage}
	stale := ErrorDescriptor{Code: ExecutionCallCursorStale, Message: callCursorStale}
	stateErrors := []ErrorDescriptor{rewinding, {Code: IndexIncomplete, Message: indexIncompleteMessage}}
	internal := nullableResult(listSchema("internalTransactions", callMembers()))
	calls := listSchema("calls", callMembers(
		always("blockNumber", quantityResult), always("transactionHash", hashResult)))
	account := stateMembers(
		always("exists", booleanResult),
		always("nonce", quantityResult),
		always("balance", quantityResult),
		always("extra", quantityResult),
		always("codeHash", hashResult),
		always("storageRoot", hashResult),
	)
	slot := stateMembers(always("slot", hashResult), always("value", hashResult))
	code := stateMembers(always("code", dataResult))
	return []Spec{
		{Name: methodIdxListInternal,
			Summary: "Returns one page of the internal calls of a transaction in call order, or null when the transaction is unknown. " +
				"Needs a store in execution mode that collected the calls of its block.",
			Params: append([]ParamDescriptor{
				patterned(described(required(idxTxHash, ParamHash), "the hash of the transaction"), patternHash32),
			}, pageParamsV2("calls")...),
			Errors:         []ErrorDescriptor{notCollected, stale, rewinding},
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListInternalTransactions, Result: &internal},
		{Name: methodIdxListExecutionCalls,
			Summary: "Returns one page of the collected calls from or to an address in a block range, in call order. " +
				"Needs a store in execution mode that collected every block of the range. " +
				"A cursor is good for the same params, limit included.",
			Params: append([]ParamDescriptor{
				address,
				quantityParam(idxFromBlock, true, "the first block of the range, a hex quantity"),
				quantityParam(idxToBlock, true,
					"the last block of the range, a hex quantity, not before fromBlock; a range spans at most 128 blocks"),
			}, pageParamsV2("calls")...),
			Errors: []ErrorDescriptor{notCollected, stale,
				{Code: SnapshotUnavailable, Message: "execution_calls_unavailable"}, rewinding},
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListExecutionCalls, Result: &calls},
		{Name: methodIdxGetExecutionAccount,
			Summary: "Returns an account of the visible execution state. Needs a store in execution mode.",
			Params:  []ParamDescriptor{address}, Errors: stateErrors, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetExecutionAccount, Result: &account},
		{Name: methodIdxGetExecutionStorage,
			Summary: "Returns a storage slot of the visible execution state. Needs a store in execution mode.",
			Params: []ParamDescriptor{address,
				patterned(described(required(idxSlot, ParamHash), "the slot: 32 bytes in hex with 0x"), patternHash32)},
			Errors: stateErrors, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetExecutionStorage, Result: &slot},
		{Name: methodIdxGetExecutionCode,
			Summary: "Returns the code of an account in the visible execution state. Needs a store in execution mode.",
			Params:  []ParamDescriptor{address}, Errors: stateErrors, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetExecutionCode, Result: &code},
	}
}
