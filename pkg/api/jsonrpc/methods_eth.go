package jsonrpc

// The read-only part of the Ethereum JSON-RPC API that is served from indexed
// data: blocks, transactions and receipts in the version 2 JSON form, and what
// a client asks a node about itself. Every protocol serves them.

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// patternHash32 is the form readHash takes.
const patternHash32 = `^0x[0-9a-fA-F]{64}$`

const (
	// clientName begins what web3_clientVersion answers, and unknownVersion
	// ends it in a build that was given no version.
	clientName     = "indexer-go"
	unknownVersion = "dev"

	// The versions rpc_modules answers: of the Ethereum namespaces, and of
	// the indexer's own, which only version 2 names.
	standardModuleVersion = "1.0"
	indexerModuleVersion  = "2.0"
)

// standardModules are the namespaces of the Ethereum API.
var standardModules = map[string]bool{"eth": true, "net": true, "web3": true, "rpc": true}

// blockByNumberRequest is the params of eth_getBlockByNumber.
type blockByNumberRequest struct {
	block blockRef
	full  bool
}

// blockByHashRequest is the params of eth_getBlockByHash.
type blockByHashRequest struct {
	hash common.Hash
	full bool
}

// hashRequest is the params of the methods that look up a transaction.
type hashRequest struct {
	hash common.Hash
}

func readBlockByNumberRequest(params json.RawMessage) (req blockByNumberRequest, rpcErr *Error) {
	values, rpcErr := positional(params, 1, "block", "full")
	if rpcErr != nil {
		return req, rpcErr
	}
	if req.block, rpcErr = readBlockRef(values[0], "block"); rpcErr != nil {
		return req, rpcErr
	}
	req.full, rpcErr = readBool(values[1], "full")
	return req, rpcErr
}

func readBlockByHashRequest(params json.RawMessage) (req blockByHashRequest, rpcErr *Error) {
	values, rpcErr := positional(params, 1, "hash", "full")
	if rpcErr != nil {
		return req, rpcErr
	}
	if req.hash, rpcErr = readHash(values[0], "hash"); rpcErr != nil {
		return req, rpcErr
	}
	req.full, rpcErr = readBool(values[1], "full")
	return req, rpcErr
}

func readHashRequest(params json.RawMessage) (req hashRequest, rpcErr *Error) {
	values, rpcErr := positional(params, 1, "hash")
	if rpcErr != nil {
		return req, rpcErr
	}
	req.hash, rpcErr = readHash(values[0], "hash")
	return req, rpcErr
}

// ethSpecs describes the standard methods.
func ethSpecs() []Spec {
	spec := func(name, summary string, result ResultSchema, builtin func(*Handler, context.Context, json.RawMessage) (interface{}, *Error), params ...ParamDescriptor) Spec {
		structure := ParamsByPosition
		if len(params) == 0 {
			structure = ParamsNone
		}
		return Spec{Name: name, Summary: summary, Params: params, ParamStructure: structure, Result: &result,
			Access: AccessRead, Protocols: Protocols(), builtin: builtin}
	}
	// withoutSnapshot is a method that reads no indexed data.
	withoutSnapshot := func(s Spec) Spec {
		s.NoSnapshot = true
		return s
	}
	hash := func(of string) ParamDescriptor {
		return described(patterned(required("hash", ParamHash), patternHash32), "the hash of the "+of+": 32 bytes in hex with 0x")
	}
	full := described(optional("full", ParamBoolean), "true for transaction objects, false (the default) for their hashes")
	block := described(patterned(required("block", ParamString), patternBlockTag),
		`a block number as a hex quantity, "latest" (the latest indexed block) or "earliest" (block 0)`)

	blockOrNull := nullableResult(refResult(shapeBlock))
	modules := ResultSchema{Type: ResultObject, AdditionalProperties: &ResultSchema{Type: ResultString}}

	return []Spec{
		withoutSnapshot(spec("eth_chainId", "Returns the chain id as a hex quantity.",
			quantityResult, (*Handler).ethChainID)),
		spec("eth_blockNumber", `Returns the latest indexed block number, "0x0" when nothing is indexed.`,
			quantityResult, (*Handler).ethBlockNumber),
		spec("eth_getBlockByNumber", "Returns an indexed block by number, null when it is not stored.",
			blockOrNull, (*Handler).ethGetBlockByNumber, block, full),
		spec("eth_getBlockByHash", "Returns an indexed block by hash, null when it is not stored.",
			blockOrNull, (*Handler).ethGetBlockByHash, hash("block"), full),
		spec("eth_getTransactionByHash", "Returns an indexed transaction, null when it is not stored.",
			nullableResult(refResult(shapeTransaction)), (*Handler).ethGetTransactionByHash, hash("transaction")),
		spec("eth_getTransactionReceipt", "Returns the receipt of an indexed transaction, null when it is not stored.",
			nullableResult(refResult(shapeReceipt)), (*Handler).ethGetTransactionReceipt, hash("transaction")),
		withoutSnapshot(spec("net_version", "Returns the chain id as a decimal string.",
			stringResult(patternDigits), (*Handler).netVersion)),
		withoutSnapshot(spec("web3_clientVersion", "Returns the name and version of the indexer.",
			stringResult(""), (*Handler).web3ClientVersion)),
		withoutSnapshot(spec("rpc_modules", "Returns the method namespaces of this protocol version.",
			modules, (*Handler).rpcModules)),
	}
}

// knownChainID returns the chain id, never 0 for an unknown one.
func (h *Handler) knownChainID(params json.RawMessage) (uint64, *Error) {
	if rpcErr := noParams(params); rpcErr != nil {
		return 0, rpcErr
	}
	if h.chainID == nil {
		return 0, NewError(InternalError, "chain id is not known", nil)
	}
	return *h.chainID, nil
}

func (h *Handler) ethChainID(_ context.Context, params json.RawMessage) (interface{}, *Error) {
	id, rpcErr := h.knownChainID(params)
	return hexutil.Uint64(id), rpcErr
}

func (h *Handler) netVersion(_ context.Context, params json.RawMessage) (interface{}, *Error) {
	id, rpcErr := h.knownChainID(params)
	return strconv.FormatUint(id, 10), rpcErr
}

func (h *Handler) ethBlockNumber(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if rpcErr := noParams(params); rpcErr != nil {
		return nil, rpcErr
	}
	height, _, rpcErr := h.latestHeight(ctx)
	return hexutil.Uint64(height), rpcErr
}

func (h *Handler) ethGetBlockByNumber(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	req, rpcErr := readBlockByNumberRequest(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.blockResult(ctx, func(ctx context.Context) (*model.Block, error) {
		number := req.block.number
		if req.block.latest {
			var err error
			if number, err = h.storage.GetLatestHeight(ctx); err != nil {
				return nil, err
			}
		}
		return h.storage.GetBlock(ctx, number)
	}, req.full)
}

func (h *Handler) ethGetBlockByHash(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	req, rpcErr := readBlockByHashRequest(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.blockResult(ctx, func(ctx context.Context) (*model.Block, error) {
		return h.storage.GetBlockByHash(ctx, req.hash)
	}, req.full)
}

func (h *Handler) ethGetTransactionByHash(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	req, rpcErr := readHashRequest(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.transactionResult(ctx, req.hash)
}

func (h *Handler) ethGetTransactionReceipt(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	req, rpcErr := readHashRequest(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.receiptResult(ctx, req.hash)
}

func (h *Handler) web3ClientVersion(_ context.Context, params json.RawMessage) (interface{}, *Error) {
	if rpcErr := noParams(params); rpcErr != nil {
		return nil, rpcErr
	}
	version := h.clientVersion
	if version == "" {
		version = unknownVersion
	}
	return clientName + "/" + version, nil
}

// rpcModules names the namespaces of the methods the call's protocol serves:
// what stands before "_" or "." in their names. Version 1 names the standard
// ones only.
func (h *Handler) rpcModules(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if rpcErr := noParams(params); rpcErr != nil {
		return nil, rpcErr
	}
	p := callProtocol(ctx)
	modules := map[string]string{}
	for name := range h.methods(p).registry {
		end := strings.IndexAny(name, "_.")
		if end <= 0 {
			continue
		}
		switch module := name[:end]; {
		case standardModules[module]:
			modules[module] = standardModuleVersion
		case p == ProtocolV2:
			modules[module] = indexerModuleVersion
		}
	}
	return modules, nil
}
