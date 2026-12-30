package jsonrpc

// The idx_* methods about EIP-7702 set code transactions. The aa.eip7702
// feature writes the authorizations; the transactions of
// a block are read from the block.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The names of the methods of this file.
const (
	methodIdxGetSetCodeAuth   = "idx_getSetCodeAuthorization"
	methodIdxListSetCodeAuths = "idx_listSetCodeAuthorizations"
	methodIdxGetSetCodeInfo   = "idx_getSetCodeInfo"
	methodIdxListSetCodeTxs   = "idx_listSetCodeTransactions"
)

// The names of their params.
const (
	idxAuthorizationIndex = "authorizationIndex"
	idxTarget             = "target"
	idxAuthority          = "authority"
	idxBlockNumber        = "blockNumber"
)

// setCodeSelectors are the exclusive selectors of the authorization list.
var setCodeSelectors = []string{idxTxHash, idxTarget, idxAuthority}

// setCodeFeature is the feature that writes the authorizations
// (internal/features/aa), which the API does not link.
const setCodeFeature = "aa.eip7702"

const shapeSetCodeAuthorization = "SetCodeAuthorization"

const listAuthorizationsFailed = "failed to list set code authorizations"

// idxSetCodeAuthorization is an authorization and what the indexer's checks
// found. Whether it took effect is left out: the record's Applied does not
// check the chain id or the nonce, and is false for a failed transaction,
// whose delegations stay.
type idxSetCodeAuthorization struct {
	TransactionHash    string  `json:"transactionHash"`
	BlockNumber        string  `json:"blockNumber"`
	BlockHash          string  `json:"blockHash"`
	TransactionIndex   string  `json:"transactionIndex"`
	AuthorizationIndex string  `json:"authorizationIndex"`
	ChainID            string  `json:"chainId"`
	Address            string  `json:"address"`
	Nonce              string  `json:"nonce"`
	YParity            string  `json:"yParity"`
	R                  string  `json:"r"`
	S                  string  `json:"s"`
	Authority          *string `json:"authority"` // null when no signer was recovered
	Error              *string `json:"error"`
	Timestamp          string  `json:"timestamp"`
}

func authorizationOf(r *port.SetCodeAuthorizationRecord) (idxSetCodeAuthorization, error) {
	if r == nil || r.ChainID == nil || r.R == nil || r.S == nil || r.AuthIndex < 0 || r.Timestamp.Unix() < 0 {
		return idxSetCodeAuthorization{}, errors.New("a set code authorization lacks a value")
	}
	out := idxSetCodeAuthorization{
		TransactionHash: r.TxHash.Hex(), BlockNumber: Quantity(r.BlockNumber), BlockHash: r.BlockHash.Hex(),
		TransactionIndex: Quantity(r.TxIndex), AuthorizationIndex: Quantity(uint64(r.AuthIndex)),
		ChainID: SignedQuantity(r.ChainID), Address: LowerAddress(r.TargetAddress), Nonce: Quantity(r.Nonce),
		YParity: Quantity(uint64(r.YParity)), R: SignedQuantity(r.R), S: SignedQuantity(r.S),
		Timestamp: Quantity(uint64(r.Timestamp.Unix())),
	}
	if r.AuthorityAddress != (common.Address{}) {
		authority := LowerAddress(r.AuthorityAddress)
		out.Authority = &authority
	}
	if r.Error != port.SetCodeErrNone {
		out.Error = &r.Error
	}
	return out, nil
}

func authorizationsOf(records []*port.SetCodeAuthorizationRecord) ([]idxSetCodeAuthorization, error) {
	out := make([]idxSetCodeAuthorization, len(records))
	for i, r := range records {
		var err error
		if out[i], err = authorizationOf(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// setCodeAuthorizationShape describes what authorizationOf writes.
func setCodeAuthorizationShape() ResultSchema {
	return objectResult(
		always("transactionHash", hashResult),
		always("blockNumber", quantityResult),
		always("blockHash", hashResult),
		always("transactionIndex", quantityResult),
		told(always("authorizationIndex", quantityResult), "the place in the authorization list of the transaction"),
		always("chainId", quantityResult),
		told(always("address", addressResult), "the account whose code is delegated to; the zero address clears a delegation"),
		always("nonce", quantityResult),
		always("yParity", quantityResult),
		always("r", quantityResult),
		always("s", quantityResult),
		told(always("authority", nullableResult(addressResult)), "the signer, null when none was recovered"),
		told(always("error", nullableResult(stringResult(""))), "the check the indexer makes that the authorization "+
			"failed, such as recovery_failed, invalid_signature or nonce_overflow; null when it failed none, which "+
			"does not mean that it took effect"),
		told(always("timestamp", quantityResult), "the time of the block in seconds"),
	)
}

// setCodeStore returns the store's set code records when aa.eip7702 covers
// every indexed block.
func (h *Handler) setCodeStore(ctx context.Context) (port.SetCodeIndexReader, *Error) {
	return h.storage, RequireFeature(ctx, MethodDeps{Storage: h.storage, Logger: h.logger}, setCodeFeature)
}

// idxGetSetCodeAuthReq is the params of idx_getSetCodeAuthorization.
type idxGetSetCodeAuthReq struct {
	TxHash             json.RawMessage `json:"txHash"`
	AuthorizationIndex json.RawMessage `json:"authorizationIndex"`
}

func (h *Handler) idxGetSetCodeAuthorization(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	const message = "failed to get the set code authorization"
	var req idxGetSetCodeAuthReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	tx, rpcErr := ReadHash(req.TxHash, idxTxHash)
	if rpcErr != nil {
		return nil, rpcErr
	}
	index, rpcErr := ReadQuantity(req.AuthorizationIndex, idxAuthorizationIndex)
	if rpcErr != nil {
		return nil, rpcErr
	}
	store, rpcErr := h.setCodeStore(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if index > maxStoredIndex {
		return nullResult(), nil
	}
	record, err := store.GetSetCodeAuthorization(ctx, tx, int(index))
	if errors.Is(err, port.ErrNotFound) {
		return nullResult(), nil
	}
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, message, err)
	}
	out, err := authorizationOf(record)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, message, err)
	}
	return out, nil
}

// idxListSetCodeAuthsReq is the params of idx_listSetCodeAuthorizations.
type idxListSetCodeAuthsReq struct {
	TxHash    json.RawMessage `json:"txHash"`
	Target    json.RawMessage `json:"target"`
	Authority json.RawMessage `json:"authority"`
	After     json.RawMessage `json:"after"`
	Limit     json.RawMessage `json:"limit"`
}

func (h *Handler) idxListSetCodeAuthorizations(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxListSetCodeAuthsReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	selected, rpcErr := ReadSelector(setCodeSelectors, req.TxHash, req.Target, req.Authority)
	if rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	switch setCodeSelectors[selected] {
	case idxTxHash:
		tx, rpcErr := ReadHash(req.TxHash, idxTxHash)
		if rpcErr != nil {
			return nil, rpcErr
		}
		return h.transactionAuthorizations(ctx, tx, page)
	case idxTarget:
		return h.addressAuthorizations(ctx, req.Target, idxTarget, page, port.SetCodeIndexReader.GetSetCodeAuthorizationsByTarget)
	default:
		return h.addressAuthorizations(ctx, req.Authority, idxAuthority, page, port.SetCodeIndexReader.GetSetCodeAuthorizationsByAuthority)
	}
}

// addressAuthorizations answers one page of a list the store pages.
func (h *Handler) addressAuthorizations(ctx context.Context, raw json.RawMessage, name string, page port.Page,
	read func(port.SetCodeIndexReader, context.Context, common.Address, port.Page) ([]*port.SetCodeAuthorizationRecord, string, error),
) (interface{}, *Error) {
	const message = listAuthorizationsFailed
	addr, rpcErr := ReadAddress(raw, name)
	if rpcErr != nil {
		return nil, rpcErr
	}
	list := listKey(methodIdxListSetCodeAuths, name, addr)
	if rpcErr := openCursor(&page, list); rpcErr != nil {
		return nil, rpcErr
	}
	store, rpcErr := h.setCodeStore(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// The zero address signs nothing: the store keeps the records without a
	// recovered signer under it.
	if name == idxAuthority && addr == (common.Address{}) {
		return listResult("authorizations", []idxSetCodeAuthorization{}, ""), nil
	}
	for range readAttempts {
		records, next, err := read(store, ctx, addr, page)
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, InvalidCursorError()
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, message, err)
		}
		if !wholePage(len(records), next, page) {
			continue
		}
		items, err := authorizationsOf(records)
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, message, err)
		}
		return listResult("authorizations", items, bindCursor(list, next)), nil
	}
	return nil, InternalFailure(ctx, h.logger, message, errShortPage)
}

// transactionAuthorizations answers one page of the authorizations of a
// transaction, in list order. A transaction holds as many as its gas pays
// for, so they are read whole and paged by their index.
func (h *Handler) transactionAuthorizations(ctx context.Context, tx common.Hash, page port.Page) (interface{}, *Error) {
	const message = listAuthorizationsFailed
	scope := "setcode-tx:" + tx.Hex()
	start := 0
	if page.After != "" {
		last, ok := decodeKeyCursor(scope, page.After)
		if !ok {
			return nil, InvalidCursorError()
		}
		start = int(last) + 1
	}
	store, rpcErr := h.setCodeStore(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	records, rpcErr := h.readAuthorizations(ctx, store, tx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	records = records[min(start, len(records)):]
	next := ""
	if len(records) > page.Limit {
		records = records[:page.Limit]
		next = encodeKeyCursor(scope, uint64(start+page.Limit-1))
	}
	items, err := authorizationsOf(records)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, message, err)
	}
	return listResult("authorizations", items, next), nil
}

// readAuthorizations reads the records of a transaction and checks that they
// are the whole authorization list of the stored transaction: the store
// leaves out a record it cannot read.
func (h *Handler) readAuthorizations(ctx context.Context, store port.SetCodeIndexReader,
	hash common.Hash) ([]*port.SetCodeAuthorizationRecord, *Error) {
	const message = listAuthorizationsFailed
	var cause error
	for range readAttempts {
		records, err := store.GetSetCodeAuthorizationsByTx(ctx, hash)
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, message, err)
		}
		tx, location, err := h.storage.GetTransaction(ctx, hash)
		if errors.Is(err, port.ErrNotFound) {
			if len(records) == 0 {
				return nil, nil
			}
			cause = errBlockMoved
			continue
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, message, err)
		}
		if tx.Hash != hash {
			cause = errBlockMoved
			continue
		}
		if cause = checkAuthorizations(records, tx, location); cause == nil {
			return records, nil
		}
	}
	return nil, InternalFailure(ctx, h.logger, message, cause, zap.Stringer("hash", hash))
}

// checkAuthorizations reports whether records are those of the authorization
// list of tx at location.
func checkAuthorizations(records []*port.SetCodeAuthorizationRecord, tx *model.Transaction, location *port.TxLocation) error {
	want := 0
	if tx.Type == types.SetCodeTxType {
		want = len(tx.AuthList)
	}
	if len(records) != want {
		return fmt.Errorf("%d records of %d authorizations", len(records), want)
	}
	for i, r := range records {
		if r == nil || r.AuthIndex != i || r.BlockHash != location.BlockHash {
			return errBlockMoved
		}
	}
	return nil
}

// idxSetCodeInfo is what the set code records say about an address.
type idxSetCodeInfo struct {
	Address           string  `json:"address"`
	AsTargetCount     int     `json:"asTargetCount"`
	AsAuthorityCount  int     `json:"asAuthorityCount"`
	LastActivityBlock *string `json:"lastActivityBlock"`
}

func (h *Handler) idxGetSetCodeInfo(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	const message = "failed to get the set code info"
	var req idxAddressReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return nil, rpcErr
	}
	store, rpcErr := h.setCodeStore(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// The stats' current delegation follows the records' Applied, and is left
	// out like it.
	stats, err := store.GetAddressSetCodeStats(ctx, addr)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, message, err, zap.Stringer("address", addr))
	}
	out := idxSetCodeInfo{Address: LowerAddress(addr),
		AsTargetCount: stats.AsTargetCount, AsAuthorityCount: stats.AsAuthorityCount}
	// By the counts, so that no block number stands for none.
	if stats.AsTargetCount+stats.AsAuthorityCount > 0 {
		block := Quantity(stats.LastActivityBlock)
		out.LastActivityBlock = &block
	}
	return out, nil
}

// idxListSetCodeTxsReq is the params of idx_listSetCodeTransactions.
type idxListSetCodeTxsReq struct {
	BlockNumber json.RawMessage `json:"blockNumber"`
	After       json.RawMessage `json:"after"`
	Limit       json.RawMessage `json:"limit"`
}

func (h *Handler) idxListSetCodeTransactions(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxListSetCodeTxsReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	number, rpcErr := ReadQuantity(req.BlockNumber, idxBlockNumber)
	if rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	latest, indexed, rpcErr := h.latestHeight(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if !indexed || number > latest {
		return nil, blockNotFound()
	}
	const message = "failed to list set code transactions"
	for range readAttempts {
		block, err := h.storage.GetBlock(ctx, number)
		if errors.Is(err, port.ErrNotFound) {
			return nil, blockNotFound()
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, message, err)
		}
		// The cursor names the block, so that a page of another block at
		// this height is not continued.
		scope := "setcode-block:" + block.Hash.Hex()
		start := 0
		if page.After != "" {
			last, ok := decodeKeyCursor(scope, page.After)
			if !ok {
				return nil, InvalidCursorError()
			}
			start = int(last) + 1
		}
		var picked []int
		next := ""
		for i := start; i < len(block.Transactions); i++ {
			if block.Transactions[i].Type != types.SetCodeTxType {
				continue
			}
			if len(picked) == page.Limit {
				next = encodeKeyCursor(scope, uint64(picked[len(picked)-1]))
				break
			}
			picked = append(picked, i)
		}
		hashes := make([]common.Hash, len(picked))
		for i, at := range picked {
			hashes[i] = block.Transactions[at].Hash
		}
		var receipts []*model.Receipt
		if len(hashes) > 0 {
			if receipts, rpcErr = h.readReceipts(ctx, hashes); rpcErr != nil {
				return nil, rpcErr
			}
		}
		if anotherBlock(block.Hash, receipts...) {
			continue
		}
		items := make([]json.RawMessage, len(picked))
		for i, at := range picked {
			var receipt *model.Receipt
			if len(receipts) > 0 {
				receipt = receipts[i]
			}
			items[i], err = jsonv2.Transaction(block.Transactions[at], &jsonv2.Location{
				BlockHash: block.Hash, BlockNumber: number, Index: uint(at),
			}, receipt)
			if err != nil {
				return nil, InternalFailure(ctx, h.logger, message, err, zap.Uint64("block", number))
			}
		}
		return listResult("transactions", items, next), nil
	}
	return nil, InternalFailure(ctx, h.logger, message, errBlockMoved, zap.Uint64("block", number))
}

// idxSetCodeSpecs describes the methods of this file.
func idxSetCodeSpecs() []Spec {
	v2 := []Protocol{ProtocolV2}
	incomplete := []ErrorDescriptor{{Code: IndexIncomplete, Message: indexIncompleteMessage}}
	txHash := patterned(described(required(idxTxHash, ParamHash), "the hash of the transaction"), patternHash32)
	selector := func(name string, t ParamType, pattern, text string) ParamDescriptor {
		p := patterned(described(optional(name, t), text+"; give exactly one of txHash, target and authority"), pattern)
		p.Nullable = true
		return p
	}
	authorization := nullableResult(refResult(shapeSetCodeAuthorization))
	authorizations := listSchema("authorizations", refResult(shapeSetCodeAuthorization))
	info := objectResult(
		always("address", addressResult),
		told(always("asTargetCount", ResultSchema{Type: ResultInteger}), "the authorizations that name the address, in effect or not"),
		told(always("asAuthorityCount", ResultSchema{Type: ResultInteger}), "the authorizations the address signed, in effect or not"),
		told(always("lastActivityBlock", nullableResult(quantityResult)), "the block of the latest of them, null when there is none"),
	)
	transactions := listSchema("transactions", refResult(shapeTransaction))
	return []Spec{
		{Name: methodIdxGetSetCodeAuth,
			Summary: "Returns one authorization of a set code transaction, or null when there is none.",
			Params: []ParamDescriptor{txHash,
				quantityParam(idxAuthorizationIndex, true, "the place in the authorization list, a hex quantity")},
			Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetSetCodeAuthorization, Result: &authorization},
		{Name: methodIdxListSetCodeAuths,
			Summary: "Returns one page of the authorizations of a transaction (in list order), or of those that name a target " +
				"or were signed by an authority (newest first). Give " + oneOf(setCodeSelectors) + ".",
			Params: append([]ParamDescriptor{
				selector(idxTxHash, ParamHash, patternHash32, "the hash of the transaction"),
				selector(idxTarget, ParamAddress, patternAddress, "the account delegated to"),
				selector(idxAuthority, ParamAddress, patternAddress, "the signer"),
			}, pageParamsV2("authorizations")...),
			Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListSetCodeAuthorizations, Result: &authorizations},
		{Name: methodIdxGetSetCodeInfo,
			Summary: "Returns how often authorizations named an address, and the block of the latest.",
			Params:  []ParamDescriptor{patterned(described(required(idxAddress, ParamAddress), "the address"), patternAddress)},
			Errors:  incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetSetCodeInfo, Result: &info},
		{Name: methodIdxListSetCodeTxs,
			Summary: "Returns one page of the set code transactions of a block, in block order.",
			Params: append([]ParamDescriptor{quantityParam(idxBlockNumber, true, "the number of the block, a hex quantity")},
				pageParamsV2("transactions")...),
			Errors:         []ErrorDescriptor{{Code: BlockNotFound, Message: msgBlockNotFound}},
			ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListSetCodeTransactions, Result: &transactions},
	}
}
