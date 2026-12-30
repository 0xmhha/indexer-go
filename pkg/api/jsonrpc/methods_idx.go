package jsonrpc

// The indexer's own methods of version 2: idx_*. They answer in the version 2
// JSON form (model_read.go) and take their params by name.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The names of the idx_* methods.
const (
	methodIdxGetLatestHeight  = "idx_getLatestHeight"
	methodIdxGetBlock         = "idx_getBlock"
	methodIdxGetTransaction   = "idx_getTransaction"
	methodIdxGetReceipt       = "idx_getReceipt"
	methodIdxListTransactions = "idx_listTransactions"
)

// The names of their params.
const (
	idxNumber           = "number"
	idxHash             = "hash"
	idxTimestamp        = "timestamp"
	idxFullTransactions = "fullTransactions"
	idxAddress          = "address"
)

// idxSelectors are the exclusive selectors of idx_getBlock.
var idxSelectors = []string{idxNumber, idxHash, idxTimestamp}

// addressIndexFeature is the feature that writes the address index
// (internal/features/address), which the API does not link.
const addressIndexFeature = "address.index"

// The answer while the address index does not cover every indexed block.
const addressIndexIncompleteMessage = "address index is not complete"

// idxGetBlockReq is the params of idx_getBlock.
type idxGetBlockReq struct {
	Number           json.RawMessage `json:"number"`
	Hash             json.RawMessage `json:"hash"`
	Timestamp        json.RawMessage `json:"timestamp"`
	FullTransactions json.RawMessage `json:"fullTransactions"`
}

// idxHashReq is the params of idx_getTransaction and idx_getReceipt.
type idxHashReq struct {
	Hash json.RawMessage `json:"hash"`
}

// idxListTransactionsReq is the params of idx_listTransactions.
type idxListTransactionsReq struct {
	Address json.RawMessage `json:"address"`
	After   json.RawMessage `json:"after"`
	Limit   json.RawMessage `json:"limit"`
}

// idxTransactionPage is the result of idx_listTransactions.
type idxTransactionPage struct {
	Transactions []json.RawMessage `json:"transactions"`
	NextCursor   *string           `json:"nextCursor"` // null on the last page
}

// idxSpecs describes the methods of this file.
func idxSpecs() []Spec {
	v2 := []Protocol{ProtocolV2}
	hash := []ParamDescriptor{patterned(described(required(idxHash, ParamHash), "the hash of the transaction"), patternHash32)}
	selector := func(name string, t ParamType, pattern, text string) ParamDescriptor {
		p := patterned(optional(name, t), pattern)
		p.Description, p.Nullable = text+"; give exactly one of number, hash and timestamp", true
		return p
	}
	after := described(optional(paramAfter, ParamString), "the nextCursor of the previous page; leave it out for the first page")
	after.Nullable = true
	limit := described(optional(paramLimit, ParamInteger),
		fmt.Sprintf("how many transactions a page holds; %d when left out", defaultPageLimit))
	limit.Minimum, limit.Maximum, limit.Nullable = bound(1), bound(maxPageLimit), true
	full := described(optional(idxFullTransactions, ParamBoolean), "true gives transaction objects, false (the default) their hashes")
	full.Nullable = true
	blockOrNull := nullableResult(refResult(shapeBlock))
	transactionOrNull := nullableResult(refResult(shapeTransaction))
	receiptOrNull := nullableResult(refResult(shapeReceipt))
	page := objectResult(
		always("transactions", arrayResult(refResult(shapeTransaction))),
		told(always("nextCursor", nullableResult(stringResult(""))), "the after of the next page, null on the last page"),
	)
	return []Spec{
		{Name: methodIdxGetLatestHeight, Summary: `Returns the latest indexed block height as a hex quantity, "0x0" when nothing is indexed.`,
			ParamStructure: ParamsNone, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetLatestHeight, Result: &quantityResult},
		{Name: methodIdxGetBlock, Summary: "Returns a block by number, hash or timestamp, or null when there is none. Give " + oneOf(idxSelectors) + ".",
			Params: []ParamDescriptor{
				selector(idxNumber, ParamString, patternQuantity, "the number of the block, a hex quantity"),
				selector(idxHash, ParamHash, patternHash32, "the hash of the block"),
				selector(idxTimestamp, ParamString, patternQuantity,
					"a time in seconds, a hex quantity: the first block at or after it, or the latest block when every block is earlier"),
				full,
			},
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetBlock, Result: &blockOrNull},
		{Name: methodIdxGetTransaction, Summary: "Returns a transaction by hash, or null when there is none.",
			Params: hash, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetTransaction, Result: &transactionOrNull},
		{Name: methodIdxGetReceipt, Summary: "Returns the receipt of a transaction, or null when it is not stored.",
			Params: hash, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetReceipt, Result: &receiptOrNull},
		{Name: methodIdxListTransactions,
			Summary: "Returns one page of the transactions of an address (as sender, recipient or fee payer), newest first, with the cursor of the next page.",
			Params: []ParamDescriptor{
				patterned(described(required(idxAddress, ParamAddress), "the address"), patternAddress),
				after,
				limit,
			},
			Errors:         []ErrorDescriptor{{Code: AddressIndexIncomplete, Message: addressIndexIncompleteMessage}},
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxListTransactions, Result: &page},
	}
}

func (h *Handler) idxGetLatestHeight(ctx context.Context, _ json.RawMessage) (interface{}, *Error) {
	height, _, rpcErr := h.latestHeight(ctx) // 0 when nothing is indexed
	if rpcErr != nil {
		return nil, rpcErr
	}
	return Quantity(height), nil
}

func (h *Handler) idxGetBlock(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxGetBlockReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	read, rpcErr := h.idxBlockReader(req)
	if rpcErr != nil {
		return nil, rpcErr
	}
	full, rpcErr := ReadBool(req.FullTransactions, idxFullTransactions)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.blockResult(ctx, read, full)
}

// idxBlockReader returns how to read the block the one selector of req names.
func (h *Handler) idxBlockReader(req idxGetBlockReq) (func(context.Context) (*model.Block, error), *Error) {
	selected, rpcErr := ReadSelector(idxSelectors, req.Number, req.Hash, req.Timestamp)
	if rpcErr != nil {
		return nil, rpcErr
	}
	switch idxSelectors[selected] {
	case idxNumber:
		n, rpcErr := ReadQuantity(req.Number, idxNumber)
		return func(ctx context.Context) (*model.Block, error) { return h.storage.GetBlock(ctx, n) }, rpcErr
	case idxHash:
		want, rpcErr := ReadHash(req.Hash, idxHash)
		return func(ctx context.Context) (*model.Block, error) { return h.storage.GetBlockByHash(ctx, want) }, rpcErr
	default:
		at, rpcErr := ReadQuantity(req.Timestamp, idxTimestamp)
		return func(ctx context.Context) (*model.Block, error) { return h.storage.GetBlockByTimestamp(ctx, at) }, rpcErr
	}
}

// idxHashParam reads the params of a method that takes one hash.
func idxHashParam(params json.RawMessage) (common.Hash, *Error) {
	var req idxHashReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return common.Hash{}, rpcErr
	}
	return ReadHash(req.Hash, idxHash)
}

func (h *Handler) idxGetTransaction(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	hash, rpcErr := idxHashParam(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.transactionResult(ctx, hash)
}

func (h *Handler) idxGetReceipt(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	hash, rpcErr := idxHashParam(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.receiptResult(ctx, hash)
}

func (h *Handler) idxListTransactions(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	addr, page, rpcErr := idxListParams(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	index, rpcErr := h.completeAddressIndex(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// A store without snapshots can roll a block back between the reads of
	// the index, the transactions and the receipts: read all of them again.
	var cause error
	for range readAttempts {
		hashes, next, err := index.GetTransactionsByAddressNewestFirst(ctx, addr, page)
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, InvalidCursorError()
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to read the address index", err)
		}
		txs, locations, err := h.storage.GetTransactions(ctx, hashes)
		if errors.Is(err, port.ErrNotFound) {
			// The index names a transaction the store does not hold.
			cause = err
			continue
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to get transactions", err)
		}
		receipts, rpcErr := h.readReceipts(ctx, hashes)
		if rpcErr != nil {
			return nil, rpcErr
		}
		out, err := encodeIdxTransactions(hashes, txs, locations, receipts)
		if errors.Is(err, errBlockMoved) {
			cause = err
			continue
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to encode transactions", err,
				zap.Stringer("address", addr))
		}
		result := idxTransactionPage{Transactions: out}
		if next != "" {
			result.NextCursor = &next
		}
		return result, nil
	}
	return nil, InternalFailure(ctx, h.logger, "failed to get transactions", cause,
		zap.Stringer("address", addr))
}

// encodeIdxTransactions writes the transactions of hashes in their order.
// receipts is empty or has one entry per hash; a nil one leaves the price
// paid out. It answers errBlockMoved when what was read does not belong
// together.
func encodeIdxTransactions(hashes []common.Hash, txs []*model.Transaction, locations []*port.TxLocation,
	receipts []*model.Receipt) ([]json.RawMessage, error) {
	if len(txs) != len(hashes) || len(locations) != len(hashes) {
		return nil, fmt.Errorf("%d transactions and %d locations for %d hashes", len(txs), len(locations), len(hashes))
	}
	out := make([]json.RawMessage, len(hashes))
	for i, tx := range txs {
		var receipt *model.Receipt
		if len(receipts) != 0 {
			receipt = receipts[i]
		}
		if tx == nil || locations[i] == nil || tx.Hash != hashes[i] || anotherBlock(locations[i].BlockHash, receipt) {
			return nil, errBlockMoved
		}
		raw, err := jsonv2.Transaction(tx, &jsonv2.Location{
			BlockHash:   locations[i].BlockHash,
			BlockNumber: locations[i].BlockHeight,
			Index:       uint(locations[i].TxIndex),
		}, receipt)
		if err != nil {
			return nil, err
		}
		out[i] = raw
	}
	return out, nil
}

// idxListParams reads the params of idx_listTransactions.
func idxListParams(params json.RawMessage) (common.Address, port.Page, *Error) {
	var (
		req  idxListTransactionsReq
		addr common.Address
		page port.Page
	)
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return addr, page, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return addr, page, rpcErr
	}
	page, rpcErr = ReadPage(req.After, req.Limit)
	return addr, page, rpcErr
}

// completeAddressIndex returns the address index when it covers every indexed
// block (featureComplete). A page of a partial index would pass for the whole
// history, so it is refused instead, with the code and message this method
// has had since before IndexIncomplete.
func (h *Handler) completeAddressIndex(ctx context.Context) (port.AddressTransactionsNewestFirst, *Error) {
	const message = addressIndexIncompleteMessage
	incomplete := NewError(AddressIndexIncomplete, message, nil)
	index, ok := h.storage.(port.AddressTransactionsNewestFirst)
	if !ok {
		return nil, incomplete
	}
	complete, rpcErr := featureComplete(ctx, h.storage, h.logger, addressIndexFeature)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if !complete {
		return nil, incomplete
	}
	return index, nil
}
