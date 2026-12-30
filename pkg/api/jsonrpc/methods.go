package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	abiDecoder "github.com/0xmhha/indexer-go/internal/abi"
	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"go.uber.org/zap"
)

// Handler handles JSON-RPC method calls
type Handler struct {
	storage       port.QueryStore
	logger        *zap.Logger
	filterManager *FilterManager
	abiDecoder    *abiDecoder.Decoder
	notifications notifications.Service // nil when notifications are off
	maxOffset     int                   // largest list offset a request may give; 0: no limit
	maxTime       time.Duration         // longest execution of the calls of one request; 0: no limit
	// statistics is the gate of the statistic methods; nil for no limit.
	statistics    *middleware.StatisticGate
	chainID       *uint64   // nil when it is not known
	clientVersion string    // the build's version; "" without one
	methodSet               // the methods of version 1
	v2            methodSet // the methods of version 2
}

// methodSet is what one protocol serves. It is not changed after NewHandler.
type methodSet struct {
	registry    map[string]*Spec // methods by name
	document    json.RawMessage  // the OpenRPC document of registry
	documentTag string           // its entity tag
}

// protocolKey is the context key of the protocol of the call being served.
type protocolKey struct{}

// callProtocol returns the protocol of the call being served; a call made
// outside the dispatcher is version 1.
func callProtocol(ctx context.Context) Protocol {
	if p, _ := ctx.Value(protocolKey{}).(Protocol); p == ProtocolV2 {
		return ProtocolV2
	}
	return ProtocolV1
}

// methods returns what protocol p serves; any value but ProtocolV2 is
// version 1.
func (h *Handler) methods(p Protocol) *methodSet {
	if p == ProtocolV2 {
		return &h.v2
	}
	return &h.methodSet
}

// Options configure a handler or a server. The zero value is what NewHandler
// and NewServer use.
type Options struct {
	// ABIDecoder is shared with the other handlers of the same store, so that
	// an ABI set or removed here takes effect in them. Whoever made it has
	// loaded the stored ABIs. Nil gives the handler a decoder of its own.
	ABIDecoder *abiDecoder.Decoder
	// ChainID is the chain id eth_chainId and net_version answer; nil when
	// it is not known.
	ChainID *uint64
	// ClientVersion is the build's version in web3_clientVersion.
	ClientVersion string
}

// NewHandler creates a new JSON-RPC handler
func NewHandler(store port.QueryStore, logger *zap.Logger) *Handler {
	return NewHandlerWithOptions(store, logger, Options{})
}

// NewHandlerWithOptions creates a new JSON-RPC handler with options.
func NewHandlerWithOptions(store port.QueryStore, logger *zap.Logger, opts Options) *Handler {
	// Before anything is started: a name taken twice panics.
	registry := newRegistry()
	h := &Handler{
		storage:       store,
		logger:        logger,
		filterManager: NewFilterManager(context.Background(), 5*time.Minute), // 5 minute filter timeout
		abiDecoder:    opts.ABIDecoder,
		maxOffset:     constants.DefaultMaxOffset,
		chainID:       opts.ChainID,
		clientVersion: opts.ClientVersion,
	}

	for _, p := range Protocols() {
		document, err := openRPC(registry[p], p)
		if err != nil {
			// The document holds strings, numbers and booleans only.
			logger.Error("failed to describe the JSON-RPC methods", zap.Error(err))
		}
		*h.methods(p) = methodSet{registry: registry[p], document: document, documentTag: documentTag(document)}
	}

	if h.abiDecoder == nil {
		h.abiDecoder = abiDecoder.NewStoredDecoder(context.Background(), store, logger)
	}

	return h
}

// Close cleans up handler resources
func (h *Handler) Close() {
	if h.filterManager != nil {
		h.filterManager.Close()
	}
}

// HandleMethod handles a method call of version 1.
func (h *Handler) HandleMethod(ctx context.Context, method string, params json.RawMessage) (interface{}, *Error) {
	return h.dispatch(ctx, ProtocolV1, method, params)
}

// dispatch handles a method call of protocol p with no time of a request.
func (h *Handler) dispatch(ctx context.Context, p Protocol, method string, params json.RawMessage) (interface{}, *Error) {
	return h.dispatchWithin(ctx, requestTime{}, p, method, params)
}

// dispatchWithin handles a method call of protocol p, in a request whose time is t.
func (h *Handler) dispatchWithin(ctx context.Context, t requestTime, p Protocol, method string, params json.RawMessage) (interface{}, *Error) {
	spec, ok := h.methods(p).registry[method]
	// Counted before anything can refuse the call.
	countCall(p, method, ok)
	// Version 1 checks the offset before it looks at the method, as it always
	// has. Version 2 checks it last, so that a name it does not serve is
	// answered as that whatever its params are.
	if p != ProtocolV2 {
		if rpcErr := checkParamsOffset(params, h.maxOffset); rpcErr != nil {
			return nil, rpcErr
		}
	}
	if !ok {
		// The notification names ask for their scope whether or not the
		// method is served.
		prefix := notificationPrefix
		if p == ProtocolV2 {
			prefix, method = notifyPrefix, clip(method)
		}
		if strings.HasPrefix(method, prefix) {
			if rpcErr := requireScope(ctx, middleware.ScopeNotifyWrite, notificationSubject); rpcErr != nil {
				return nil, rpcErr
			}
		}
		return nil, NewError(MethodNotFound, fmt.Sprintf("method '%s' not found", method), nil)
	}
	if spec.Scope != "" && spec.Scope != middleware.ScopePublicRead {
		if rpcErr := requireScope(ctx, spec.Scope, spec.scopeSubject()); rpcErr != nil {
			return nil, rpcErr
		}
	}
	if p == ProtocolV2 {
		checked, rpcErr := checkNamedParams(spec, params)
		if rpcErr == nil {
			rpcErr = checkParamsOffset(checked, h.maxOffset)
		}
		if rpcErr != nil {
			return nil, rpcErr
		}
		params = checked
	}
	ctx = context.WithValue(ctx, protocolKey{}, p)
	// The name goes with a failure into the log.
	ctx = context.WithValue(ctx, methodKey{}, method)
	// A method that changes data is not cut once it has started: the client
	// must not read "timed out" for a change that was stored.
	if spec.Access == AccessMutate {
		return h.call(ctx, spec, params)
	}
	ctx, cancel := t.bound(ctx)
	defer cancel()
	// The slot is taken before read opens its snapshot: a waiting call holds
	// no connection.
	if spec.Statistic {
		release, err := h.statistics.Acquire(ctx)
		if err != nil {
			return nil, h.refused(ctx, method, t, err)
		}
		defer release()
	}
	result, rpcErr := h.read(ctx, spec, params)
	// What a method answered after its time ended is discarded, failed or
	// not: it may have left out what it could not read.
	if endedByTimeLimit(ctx) && (!spec.keepsLateAnswer || rpcErr != nil) {
		return nil, h.timedOut(method, t)
	}
	return result, rpcErr
}

// read runs a reading method, inside a query snapshot if it takes one.
func (h *Handler) read(ctx context.Context, spec *Spec, params json.RawMessage) (interface{}, *Error) {
	if !spec.usesSnapshot() {
		return h.call(ctx, spec, params)
	}
	var result interface{}
	var rpcErr *Error
	err := port.WithQuerySnapshot(ctx, h.storage, func(view context.Context) error { result, rpcErr = h.call(view, spec, params); return nil })
	if err != nil {
		logFailure(ctx, h.logger, "query snapshot unavailable", err)
		return nil, NewError(SnapshotUnavailable, "query snapshot unavailable", map[string]interface{}{"retryable": errors.Is(err, port.ErrExecutionRewinding), "reason": publicerror.Text(err)})
	}
	return result, rpcErr
}

// call runs the handler of spec.
func (h *Handler) call(ctx context.Context, spec *Spec, params json.RawMessage) (interface{}, *Error) {
	if spec.builtin != nil {
		return spec.builtin(h, ctx, params)
	}
	return spec.Handler(ctx, MethodDeps{Storage: h.storage, Logger: h.logger}, params)
}

// coreSpecs describes the methods of this file.
func coreSpecs() []Spec {
	return []Spec{
		{Name: discoverMethod, Summary: "Returns the OpenRPC document that describes the methods.",
			ParamStructure: ParamsNone, Access: AccessRead, NoSnapshot: true, Protocols: Protocols(), builtin: (*Handler).discover,
			Result: &anyMembers},
		{Name: "getLatestHeight", Summary: "Returns the latest indexed block height.",
			ParamStructure: ParamsNone, Access: AccessRead, builtin: (*Handler).getLatestHeight},
		{Name: "getBlock", Summary: "Returns a block by number.",
			Params: []ParamDescriptor{{Name: "number", Type: ParamNumeric, Required: true,
				Description: "a number, or a string of decimal digits", Pattern: patternDigits}},
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getBlock},
		{Name: "getBlockByHash", Summary: "Returns a block by hash.",
			Params:         []ParamDescriptor{required("hash", ParamHash)},
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getBlockByHash},
		{Name: "getTxResult", Summary: "Returns a transaction by hash.",
			Params:         []ParamDescriptor{required("hash", ParamHash)},
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getTxResult},
		{Name: "getTxReceipt", Summary: "Returns the receipt of a transaction.",
			Params:         []ParamDescriptor{required("hash", ParamHash)},
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getTxReceipt},
	}
}

// getLatestHeight returns the latest indexed block height
func (h *Handler) getLatestHeight(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	height, err := h.storage.GetLatestHeight(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return map[string]interface{}{
				"height": uint64(0),
			}, nil
		}
		return nil, InternalFailure(ctx, h.logger, "failed to get latest height", err)
	}

	return map[string]interface{}{
		"height": height,
	}, nil
}

// getBlock returns a block by number
func (h *Handler) getBlock(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Number interface{} `json:"number"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Number == nil {
		return nil, NewError(InvalidParams, "missing required parameter: number", nil)
	}

	// Parse block number (can be string or number)
	var blockNumber uint64
	switch v := p.Number.(type) {
	case float64:
		blockNumber = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid block number format", err.Error())
		}
		blockNumber = num
	default:
		return nil, NewError(InvalidParams, "block number must be a string or number", nil)
	}

	block, err := h.storage.GetBlock(ctx, blockNumber)
	if err != nil {
		if err == port.ErrNotFound {
			return nil, NewError(InternalError, "block not found", nil)
		}
		return nil, InternalFailure(ctx, h.logger, "failed to get block", err, zap.Uint64("number", blockNumber))
	}

	return h.blockToJSON(block), nil
}

// getBlockByHash returns a block by hash
func (h *Handler) getBlockByHash(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Hash string `json:"hash"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Hash == "" {
		return nil, NewError(InvalidParams, "missing required parameter: hash", nil)
	}

	hash := common.HexToHash(p.Hash)
	block, err := h.storage.GetBlockByHash(ctx, hash)
	if err != nil {
		if err == port.ErrNotFound {
			return nil, NewError(InternalError, "block not found", nil)
		}
		return nil, InternalFailure(ctx, h.logger, "failed to get block", err, zap.String("hash", p.Hash))
	}

	return h.blockToJSON(block), nil
}

// getTxResult returns a transaction by hash
func (h *Handler) getTxResult(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Hash string `json:"hash"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Hash == "" {
		return nil, NewError(InvalidParams, "missing required parameter: hash", nil)
	}

	hash := common.HexToHash(p.Hash)
	tx, location, err := h.storage.GetTransaction(ctx, hash)
	if err != nil {
		if err == port.ErrNotFound {
			return nil, NewError(InternalError, "transaction not found", nil)
		}
		return nil, InternalFailure(ctx, h.logger, "failed to get transaction", err, zap.String("hash", p.Hash))
	}

	return h.transactionToJSON(ctx, tx, location), nil
}

// getTxReceipt returns a transaction receipt by hash
func (h *Handler) getTxReceipt(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Hash string `json:"hash"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Hash == "" {
		return nil, NewError(InvalidParams, "missing required parameter: hash", nil)
	}

	hash := common.HexToHash(p.Hash)
	receipt, err := h.storage.GetReceipt(ctx, hash)
	if err != nil {
		if err == port.ErrNotFound {
			return nil, NewError(InternalError, "receipt not found", nil)
		}
		return nil, InternalFailure(ctx, h.logger, "failed to get receipt", err, zap.String("hash", p.Hash))
	}

	return h.receiptToJSON(gethconv.ReceiptToGeth(receipt)), nil
}

// blockToJSON converts a block to JSON-friendly format. Hashes are the ones
// the chain reports.
func (h *Handler) blockToJSON(block *model.Block) map[string]interface{} {
	transactions := make([]interface{}, len(block.Transactions))
	for i, tx := range block.Transactions {
		transactions[i] = tx.Hash.Hex()
	}

	uncleHashes := make([]interface{}, len(block.Uncles))
	for i, uncle := range block.Uncles {
		uncleHashes[i] = uncle.Hex()
	}

	difficulty := block.Difficulty
	if difficulty == nil {
		difficulty = new(big.Int)
	}

	result := map[string]interface{}{
		"number":           fmt.Sprintf("0x%x", block.Number),
		"hash":             block.Hash.Hex(),
		"parentHash":       block.ParentHash.Hex(),
		"nonce":            fmt.Sprintf("0x%x", block.Nonce),
		"sha3Uncles":       block.UncleHash.Hex(),
		"logsBloom":        fmt.Sprintf("0x%x", types.BytesToBloom(block.Bloom).Bytes()),
		"transactionsRoot": block.TxRoot.Hex(),
		"stateRoot":        block.StateRoot.Hex(),
		"receiptsRoot":     block.ReceiptRoot.Hex(),
		"miner":            block.Miner.Hex(),
		"difficulty":       fmt.Sprintf("0x%x", difficulty),
		"totalDifficulty":  nil, // not tracked
		"extraData":        fmt.Sprintf("0x%x", block.Extra),
		"size":             fmt.Sprintf("0x%x", block.Size),
		"gasLimit":         fmt.Sprintf("0x%x", block.GasLimit),
		"gasUsed":          fmt.Sprintf("0x%x", block.GasUsed),
		"timestamp":        fmt.Sprintf("0x%x", block.Time),
		"transactions":     transactions,
		"uncles":           uncleHashes,
	}

	if block.BaseFee != nil {
		result["baseFeePerGas"] = fmt.Sprintf("0x%x", block.BaseFee)
	}
	if block.WithdrawalsRoot != nil {
		result["withdrawalsRoot"] = block.WithdrawalsRoot.Hex()
	}
	if block.BlobGasUsed != nil {
		result["blobGasUsed"] = fmt.Sprintf("0x%x", *block.BlobGasUsed)
	}
	if block.ExcessBlobGas != nil {
		result["excessBlobGas"] = fmt.Sprintf("0x%x", *block.ExcessBlobGas)
	}

	return result
}

// transactionToJSON converts a transaction to JSON-friendly format. The
// hash, type and sender are the ones the chain reports.
func (h *Handler) transactionToJSON(ctx context.Context, tx *model.Transaction, location *port.TxLocation) map[string]interface{} {
	if location == nil {
		location = &port.TxLocation{}
	}
	result := map[string]interface{}{
		"blockHash":        location.BlockHash.Hex(),
		"blockNumber":      fmt.Sprintf("0x%x", location.BlockHeight),
		"from":             tx.From.Hex(),
		"gas":              fmt.Sprintf("0x%x", tx.Gas),
		"gasPrice":         fmt.Sprintf("0x%x", orZero(tx.GasPrice)),
		"hash":             tx.Hash.Hex(),
		"input":            fmt.Sprintf("0x%x", tx.Input),
		"nonce":            fmt.Sprintf("0x%x", tx.Nonce),
		"to":               nil,
		"contractAddress":  nil,
		"transactionIndex": fmt.Sprintf("0x%x", location.TxIndex),
		"value":            fmt.Sprintf("0x%x", orZero(tx.Value)),
		"type":             fmt.Sprintf("0x%x", tx.Type),
		"v":                fmt.Sprintf("0x%x", orZero(tx.Signature.V)),
		"r":                fmt.Sprintf("0x%x", orZero(tx.Signature.R)),
		"s":                fmt.Sprintf("0x%x", orZero(tx.Signature.S)),
	}

	if tx.To != nil {
		result["to"] = tx.To.Hex()
	} else {
		// Contract creation transaction - look up the receipt to get the contract address
		if h.storage != nil {
			receipt, err := h.storage.GetReceipt(ctx, tx.Hash)
			if err == nil && receipt != nil && receipt.ContractAddress != nil {
				result["contractAddress"] = receipt.ContractAddress.Hex()
			}
		}
	}

	// EIP-1559 fields (and later fee-market types). Like nodes, a mined
	// transaction reports the price it paid as gasPrice (its receipt's
	// effective gas price), not its fee cap.
	if tx.Type >= types.DynamicFeeTxType {
		result["maxFeePerGas"] = fmt.Sprintf("0x%x", orZero(tx.GasFeeCap))
		result["maxPriorityFeePerGas"] = fmt.Sprintf("0x%x", orZero(tx.GasTipCap))
		if h.storage != nil && location.BlockHash != (common.Hash{}) {
			if receipt, err := h.storage.GetReceipt(ctx, tx.Hash); err == nil && receipt != nil && receipt.EffectiveGasPrice != nil {
				result["gasPrice"] = fmt.Sprintf("0x%x", receipt.EffectiveGasPrice)
			}
		}
	}

	if tx.ChainID != nil {
		result["chainId"] = fmt.Sprintf("0x%x", tx.ChainID)
	}

	// Access list for EIP-2930 and later typed transactions
	if tx.Type >= types.AccessListTxType {
		accessListJSON := make([]interface{}, len(tx.AccessList))
		for i, entry := range tx.AccessList {
			storageKeys := make([]interface{}, len(entry.StorageKeys))
			for j, key := range entry.StorageKeys {
				storageKeys[j] = key.Hex()
			}
			accessListJSON[i] = map[string]interface{}{
				"address":     entry.Address.Hex(),
				"storageKeys": storageKeys,
			}
		}
		result["accessList"] = accessListJSON
	}

	// EIP-7702 SetCode transaction (type 0x04 = 4)
	if tx.Type == types.SetCodeTxType && len(tx.AuthList) > 0 {
		authListJSON := make([]interface{}, len(tx.AuthList))
		for i, auth := range tx.AuthList {
			authListJSON[i] = map[string]interface{}{
				"chainId": fmt.Sprintf("0x%x", orZero(auth.ChainID).Bytes()),
				"address": auth.Address.Hex(),
				"nonce":   fmt.Sprintf("0x%x", auth.Nonce),
				"yParity": fmt.Sprintf("0x%x", auth.V),
				"r":       fmt.Sprintf("0x%x", orZero(auth.R).Bytes()),
				"s":       fmt.Sprintf("0x%x", orZero(auth.S).Bytes()),
			}
		}
		result["authorizationList"] = authListJSON
	}

	// Fee Delegation transaction (type 0x16 = 22). fv/fr/fs are the node's
	// field names; feePayerSignatures is kept for existing clients.
	if feePayer, v, r, s, ok := h.feeDelegation(tx); ok {
		result["feePayer"] = feePayer.Hex()
		result["fv"] = fmt.Sprintf("0x%x", orZero(v))
		result["fr"] = fmt.Sprintf("0x%x", orZero(r))
		result["fs"] = fmt.Sprintf("0x%x", orZero(s))
		result["feePayerSignatures"] = []interface{}{map[string]interface{}{
			"v": v.String(),
			"r": fmt.Sprintf("0x%x", r),
			"s": fmt.Sprintf("0x%x", s),
		}}
	}

	return result
}

// feeDelegation returns the fee payer and its signature of a fee delegation
// transaction, as the chain profile decoded it.
func (h *Handler) feeDelegation(tx *model.Transaction) (common.Address, *big.Int, *big.Int, *big.Int, bool) {
	fd, ok := chains.FeeDelegationOf(tx)
	if !ok {
		return common.Address{}, nil, nil, nil, false
	}
	return fd.Payer, fd.V, fd.R, fd.S, true
}

// models reads blocks and transactions as the chain-neutral model.

func orZero(x *big.Int) *big.Int {
	if x == nil {
		return new(big.Int)
	}
	return x
}

// receiptToJSON converts a receipt to JSON-friendly format
func (h *Handler) receiptToJSON(receipt *types.Receipt) map[string]interface{} {
	logs := make([]interface{}, len(receipt.Logs))
	for i, log := range receipt.Logs {
		topics := make([]interface{}, len(log.Topics))
		for j, topic := range log.Topics {
			topics[j] = topic.Hex()
		}

		logs[i] = map[string]interface{}{
			"address":          log.Address.Hex(),
			"topics":           topics,
			"data":             fmt.Sprintf("0x%x", log.Data),
			"blockNumber":      fmt.Sprintf("0x%x", log.BlockNumber),
			"transactionHash":  log.TxHash.Hex(),
			"transactionIndex": fmt.Sprintf("0x%x", log.TxIndex),
			"blockHash":        log.BlockHash.Hex(),
			"logIndex":         fmt.Sprintf("0x%x", log.Index),
			"removed":          log.Removed,
		}
	}

	result := map[string]interface{}{
		"transactionHash":   receipt.TxHash.Hex(),
		"transactionIndex":  fmt.Sprintf("0x%x", receipt.TransactionIndex),
		"blockHash":         receipt.BlockHash.Hex(),
		"blockNumber":       fmt.Sprintf("0x%x", receipt.BlockNumber),
		"from":              nil, // Not available in receipt
		"to":                nil, // Not available in receipt
		"cumulativeGasUsed": fmt.Sprintf("0x%x", receipt.CumulativeGasUsed),
		"effectiveGasPrice": fmt.Sprintf("0x%x", receipt.EffectiveGasPrice),
		"gasUsed":           fmt.Sprintf("0x%x", receipt.GasUsed),
		"contractAddress":   nil,
		"logs":              logs,
		"logsBloom":         fmt.Sprintf("0x%x", receipt.Bloom[:]),
		"type":              fmt.Sprintf("0x%x", receipt.Type),
		"status":            fmt.Sprintf("0x%x", receipt.Status),
	}

	if receipt.ContractAddress != (common.Address{}) {
		result["contractAddress"] = receipt.ContractAddress.Hex()
	}

	return result
}

// requireScope returns nil when the request's API key holds scope. It
// returns Unauthorized when there is no accepted key and Forbidden when the
// key lacks the scope.
func requireScope(ctx context.Context, scope middleware.Scope, what string) *Error {
	err := middleware.RequireScope(ctx, scope)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, middleware.ErrNoAPIKey):
		return NewError(Unauthorized, what+" need an API key (api.keys; X-API-Key header)", nil)
	default:
		return NewError(Forbidden, what+" need the "+string(scope)+" scope (api.key_scopes)", nil)
	}
}
