package jsonrpc

// The indexer's own methods of version 2: idx_*. They answer in the version 2
// JSON form (model_read.go) and take their params by name.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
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
	idxAfter            = "after"
	idxLimit            = "limit"
)

// The pages of idx_listTransactions.
const (
	idxDefaultLimit = 20
	idxMaxLimit     = 100
)

// patternIdxHash is the pattern of the hashes idx_* takes.
const patternIdxHash = `^0x[0-9a-fA-F]{64}$`

// idxOneSelector is why idx_getBlock refuses none or several selectors.
const idxOneSelector = "exactly one of number, hash and timestamp"

// idxBadCursor is why an after is refused.
const idxBadCursor = "after is not a cursor of this list"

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
	hash := []ParamDescriptor{patterned(described(required(idxHash, ParamHash), "the hash of the transaction"), patternIdxHash)}
	selector := func(name string, t ParamType, pattern, text string) ParamDescriptor {
		p := patterned(optional(name, t), pattern)
		p.Description, p.Nullable = text+"; give exactly one of number, hash and timestamp", true
		return p
	}
	after := described(optional(idxAfter, ParamString), "the nextCursor of the previous page; leave it out for the first page")
	after.Nullable = true
	limit := described(optional(idxLimit, ParamInteger),
		fmt.Sprintf("how many transactions a page holds; %d when left out", idxDefaultLimit))
	limit.Minimum, limit.Maximum, limit.Nullable = bound(1), bound(idxMaxLimit), true
	full := described(optional(idxFullTransactions, ParamBoolean), "true gives transaction objects, false (the default) their hashes")
	full.Nullable = true
	return []Spec{
		{Name: methodIdxGetLatestHeight, Summary: `Returns the latest indexed block height as a hex quantity, "0x0" when nothing is indexed.`,
			ParamStructure: ParamsNone, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetLatestHeight},
		{Name: methodIdxGetBlock, Summary: "Returns a block by number, hash or timestamp, or null when there is none. Give " + idxOneSelector + ".",
			Params: []ParamDescriptor{
				selector(idxNumber, ParamString, patternQuantity, "the number of the block, a hex quantity"),
				selector(idxHash, ParamHash, patternIdxHash, "the hash of the block"),
				selector(idxTimestamp, ParamString, patternQuantity,
					"a time in seconds, a hex quantity: the first block at or after it, or the latest block when every block is earlier"),
				full,
			},
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetBlock},
		{Name: methodIdxGetTransaction, Summary: "Returns a transaction by hash, or null when there is none.",
			Params: hash, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetTransaction},
		{Name: methodIdxGetReceipt, Summary: "Returns the receipt of a transaction, or null when it is not stored.",
			Params: hash, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxGetReceipt},
		{Name: methodIdxListTransactions,
			Summary: "Returns one page of the transactions of an address (as sender, recipient or fee payer), newest first, with the cursor of the next page.",
			Params: []ParamDescriptor{
				patterned(described(required(idxAddress, ParamAddress), "the address"), patternAddress),
				after,
				limit,
			},
			Errors:         []ErrorDescriptor{{Code: AddressIndexIncomplete, Message: addressIndexIncompleteMessage}},
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2, builtin: (*Handler).idxListTransactions},
	}
}

// decodeIdxParams reads by-name params, whose member names the dispatcher has
// checked.
func decodeIdxParams(params json.RawMessage, req any) *Error {
	if err := json.Unmarshal(params, req); err != nil {
		return invalidParams("params are not readable")
	}
	return nil
}

// given returns raw, or nil for a member that is null: the same as left out.
func given(raw json.RawMessage) json.RawMessage {
	if string(raw) == "null" {
		return nil
	}
	return raw
}

func (h *Handler) idxGetLatestHeight(ctx context.Context, _ json.RawMessage) (interface{}, *Error) {
	height, _, rpcErr := h.latestHeight(ctx) // 0 when nothing is indexed
	if rpcErr != nil {
		return nil, rpcErr
	}
	return hexutil.EncodeUint64(height), nil
}

func (h *Handler) idxGetBlock(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxGetBlockReq
	if rpcErr := decodeIdxParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	read, rpcErr := h.idxBlockReader(req)
	if rpcErr != nil {
		return nil, rpcErr
	}
	full, rpcErr := readBool(given(req.FullTransactions), idxFullTransactions)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.blockResult(ctx, read, full)
}

// idxBlockReader returns how to read the block the one selector of req names.
func (h *Handler) idxBlockReader(req idxGetBlockReq) (func(context.Context) (*model.Block, error), *Error) {
	number, hash, timestamp := given(req.Number), given(req.Hash), given(req.Timestamp)
	selectors := 0
	for _, raw := range []json.RawMessage{number, hash, timestamp} {
		if raw != nil {
			selectors++
		}
	}
	if selectors != 1 {
		return nil, invalidParams(idxOneSelector)
	}
	switch {
	case number != nil:
		n, rpcErr := readQuantity(number, idxNumber)
		return func(ctx context.Context) (*model.Block, error) { return h.storage.GetBlock(ctx, n) }, rpcErr
	case hash != nil:
		want, rpcErr := readHash(hash, idxHash)
		return func(ctx context.Context) (*model.Block, error) { return h.storage.GetBlockByHash(ctx, want) }, rpcErr
	default:
		at, rpcErr := readQuantity(timestamp, idxTimestamp)
		return func(ctx context.Context) (*model.Block, error) { return h.storage.GetBlockByTimestamp(ctx, at) }, rpcErr
	}
}

// idxHashParam reads the params of a method that takes one hash.
func idxHashParam(params json.RawMessage) (common.Hash, *Error) {
	var req idxHashReq
	if rpcErr := decodeIdxParams(params, &req); rpcErr != nil {
		return common.Hash{}, rpcErr
	}
	if given(req.Hash) == nil {
		return common.Hash{}, invalidParams("missing " + idxHash)
	}
	return readHash(req.Hash, idxHash)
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
			return nil, invalidParams(idxBadCursor)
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
	)
	page := port.FirstPage(idxDefaultLimit)
	if rpcErr := decodeIdxParams(params, &req); rpcErr != nil {
		return addr, page, rpcErr
	}
	if given(req.Address) == nil {
		return addr, page, invalidParams("missing " + idxAddress)
	}
	addr, rpcErr := readAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return addr, page, rpcErr
	}
	if raw := given(req.Limit); raw != nil {
		n, err := strconv.Atoi(string(raw))
		if err != nil || n < 1 || n > idxMaxLimit {
			return addr, page, invalidParams(fmt.Sprintf("%s must be an integer from 1 to %d", idxLimit, idxMaxLimit))
		}
		page.Limit = n
	}
	if raw := given(req.After); raw != nil {
		after, rpcErr := readString(raw, idxAfter)
		if rpcErr != nil {
			return addr, page, rpcErr
		}
		// The store reads "" as the first page, which no page answers with.
		if after == "" {
			return addr, page, invalidParams(idxBadCursor)
		}
		page.After = after
	}
	return addr, page, nil
}

// completeAddressIndex returns the address index when it covers every indexed
// block: address.index active without a gap, the check GraphQL makes before
// it reads the index. A page of a partial index would pass for the whole
// history, so it is refused instead.
func (h *Handler) completeAddressIndex(ctx context.Context) (port.AddressTransactionsNewestFirst, *Error) {
	const message = addressIndexIncompleteMessage
	incomplete := NewError(AddressIndexIncomplete, message, nil)
	index, ok := h.storage.(port.AddressTransactionsNewestFirst)
	if !ok {
		return nil, incomplete
	}
	states, ok := h.storage.(interface {
		FeatureStates(ctx context.Context) (map[string]port.FeatureState, error)
	})
	if !ok {
		return nil, incomplete
	}
	all, err := states.FeatureStates(ctx)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to read the feature states", err)
	}
	if state, ok := all[addressIndexFeature]; !ok || !state.Active || state.Gap != nil {
		return nil, incomplete
	}
	return index, nil
}
