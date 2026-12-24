package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"
)

// eth_getLogs implements the Ethereum JSON-RPC eth_getLogs method
// https://ethereum.org/en/developers/docs/apis/json-rpc/#eth_getlogs
func (h *Handler) ethGetLogs(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p []struct {
		FromBlock interface{}   `json:"fromBlock,omitempty"`
		ToBlock   interface{}   `json:"toBlock,omitempty"`
		Address   interface{}   `json:"address,omitempty"`
		Topics    []interface{} `json:"topics,omitempty"`
		BlockHash *string       `json:"blockHash,omitempty"`
		Decode    *bool         `json:"decode,omitempty"` // Optional: decode logs using ABI
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if len(p) == 0 {
		return nil, NewError(InvalidParams, "missing filter parameter", nil)
	}

	filterParam := p[0]

	// blockHash and block range are mutually exclusive
	if filterParam.BlockHash != nil && (filterParam.FromBlock != nil || filterParam.ToBlock != nil) {
		return nil, NewError(InvalidParams, "cannot specify both blockHash and block range", nil)
	}

	// Build filter
	filter := &port.LogFilter{}

	// Address and topics are parsed and size-checked first, so an oversized
	// filter is refused whatever the block selection does.
	// Parse address filter
	if filterParam.Address != nil {
		switch addr := filterParam.Address.(type) {
		case string:
			// Single address
			filter.Addresses = []common.Address{common.HexToAddress(addr)}
		case []interface{}:
			// Multiple addresses
			filter.Addresses = make([]common.Address, len(addr))
			for i, a := range addr {
				addrStr, ok := a.(string)
				if !ok {
					return nil, NewError(InvalidParams, "invalid address format", nil)
				}
				filter.Addresses[i] = common.HexToAddress(addrStr)
			}
		default:
			return nil, NewError(InvalidParams, "invalid address parameter type", nil)
		}
	}

	// Parse topics filter
	if len(filterParam.Topics) > 0 {
		filter.Topics = make([][]common.Hash, len(filterParam.Topics))
		for i, topicParam := range filterParam.Topics {
			if topicParam == nil {
				// nil means "any value" for this position
				filter.Topics[i] = nil
				continue
			}

			switch topic := topicParam.(type) {
			case string:
				// Single topic
				filter.Topics[i] = []common.Hash{common.HexToHash(topic)}
			case []interface{}:
				// Multiple topic options (OR)
				filter.Topics[i] = make([]common.Hash, len(topic))
				for j, t := range topic {
					topicStr, ok := t.(string)
					if !ok {
						return nil, NewError(InvalidParams, "invalid topic format", nil)
					}
					filter.Topics[i][j] = common.HexToHash(topicStr)
				}
			default:
				return nil, NewError(InvalidParams, "invalid topic parameter type", nil)
			}
		}
	}

	if rpcErr := validateLogFilterSize(filter); rpcErr != nil {
		return nil, rpcErr
	}

	// Handle blockHash case
	if filterParam.BlockHash != nil {
		blockHash := common.HexToHash(*filterParam.BlockHash)
		block, err := h.storage.GetBlockByHash(ctx, blockHash)
		if err != nil {
			if err == port.ErrNotFound {
				return nil, NewError(InternalError, "block not found", nil)
			}
			return nil, InternalFailure(ctx, h.logger, "failed to get block", err, zap.String("hash", *filterParam.BlockHash))
		}
		blockNum := block.Number
		if blockNum == 0 {
			// The genesis block has no logs. A range of block 0 would not say so:
			// the stores read a ToBlock of 0 as "up to latest".
			return []interface{}{}, nil
		}
		filter.FromBlock = blockNum
		filter.ToBlock = blockNum
	} else {
		// Parse fromBlock
		if filterParam.FromBlock != nil {
			fromBlock, err := h.parseBlockNumber(filterParam.FromBlock)
			if err != nil {
				return nil, failure(ctx, h.logger, InvalidParams, "invalid fromBlock", err)
			}
			filter.FromBlock = fromBlock
		} else {
			filter.FromBlock = 0 // Default to genesis
		}

		// Parse toBlock
		if filterParam.ToBlock != nil {
			toBlock, err := h.parseBlockNumber(filterParam.ToBlock)
			if err != nil {
				return nil, failure(ctx, h.logger, InvalidParams, "invalid toBlock", err)
			}
			filter.ToBlock = toBlock
		} else {
			// Default to latest
			latestHeight, err := h.storage.GetLatestHeight(ctx)
			if err != nil && err != port.ErrNotFound {
				return nil, InternalFailure(ctx, h.logger, "failed to get latest height", err)
			}
			filter.ToBlock = latestHeight
		}
	}

	// Get logs from storage
	logs, rpcErr := h.getLogsBounded(ctx, filter)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if filterParam.BlockHash != nil {
		// The stores filter by number; keep only the requested block's logs.
		logs = logsOfBlock(logs, common.HexToHash(*filterParam.BlockHash))
	}

	// Check if decoding is requested
	decode := false
	if filterParam.Decode != nil {
		decode = *filterParam.Decode
	}

	// Convert logs to JSON format
	return h.encodeLogs(ctx, logs, decode)
}

const (
	// maxLogsBlockRange is the most blocks one eth_getLogs or
	// eth_getFilterLogs range may span.
	maxLogsBlockRange = 10000
	// maxLogsRows is the most logs one of those calls may return.
	maxLogsRows = 10000
	// logsChunkBlocks is the block span of one storage read: the range is
	// read in pieces so a call over the row limit stops early instead of
	// loading every log of the range.
	logsChunkBlocks = 1000
)

// getLogsBounded reads the logs of filter in pieces of logsChunkBlocks blocks,
// in ascending block order, as one call over the whole range would return
// them. A ToBlock of 0 is open-ended for the stores (port.LogFilter: up to the
// latest block), so it is bounded as the latest indexed height. It refuses a
// range over maxLogsBlockRange blocks before reading anything and stops once
// more than maxLogsRows logs have been read (LimitExceeded). The upper bound is
// fixed once, here, and every read names its own range, so a head that moves
// during the call widens nothing. An empty chain returns no logs without a read,
// and an inverted range is an error (InvalidBlockRange), as go-ethereum answers it.
func (h *Handler) getLogsBounded(ctx context.Context, filter *port.LogFilter) ([]*model.Log, *Error) {
	from, to := filter.FromBlock, filter.ToBlock
	if to == 0 {
		latest, err := h.storage.GetLatestHeight(ctx)
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return nil, InternalFailure(ctx, h.logger, "failed to get latest height", err)
		}
		to = latest
	}
	if to == 0 {
		// Nothing is indexed. It is not read: a ToBlock of 0 would be read as
		// "up to latest" if the head moved meanwhile.
		return nil, nil
	}
	if from > to {
		return nil, errInvalidBlockRange()
	}
	if to-from >= maxLogsBlockRange {
		return nil, NewError(LimitExceeded, fmt.Sprintf("query exceeds max block range %d", maxLogsBlockRange), nil)
	}
	var logs []*model.Log
	for start := from; ; {
		if err := ctx.Err(); err != nil {
			return nil, InternalFailure(ctx, h.logger, "request canceled", err)
		}
		end := to
		if to-start >= logsChunkBlocks {
			end = start + logsChunkBlocks - 1
		}
		chunk := *filter
		chunk.FromBlock, chunk.ToBlock = start, end
		part, rpcErr := h.readLogs(ctx, &chunk)
		if rpcErr != nil {
			return nil, rpcErr
		}
		logs = append(logs, part...)
		if len(logs) > maxLogsRows {
			return nil, rowLimitError()
		}
		if end == to {
			return logs, nil
		}
		start = end + 1
	}
}

// logsOfBlock returns the logs of logs that belong to the block with hash.
func logsOfBlock(logs []*model.Log, hash common.Hash) []*model.Log {
	kept := make([]*model.Log, 0, len(logs))
	for _, l := range logs {
		if l != nil && l.BlockHash == hash {
			kept = append(kept, l)
		}
	}
	return kept
}

func errInvalidBlockRange() *Error {
	return NewError(InvalidBlockRange, "invalid block range params", nil)
}

func rowLimitError() *Error {
	return NewError(LimitExceeded, fmt.Sprintf("query returned more than %d results", maxLogsRows), nil)
}

func (h *Handler) readLogs(ctx context.Context, filter *port.LogFilter) ([]*model.Log, *Error) {
	logs, err := h.storage.GetLogs(ctx, filter)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to get logs", err)
	}
	return logs, nil
}

// parseBlockNumber parses a block number parameter
// Supports: "earliest", "latest", "pending", hex number, decimal number
func (h *Handler) parseBlockNumber(blockParam interface{}) (uint64, error) {
	switch v := blockParam.(type) {
	case string:
		switch v {
		case "earliest":
			return 0, nil
		case "latest":
			latestHeight, err := h.storage.GetLatestHeight(context.Background())
			if err != nil && err != port.ErrNotFound {
				return 0, fmt.Errorf("failed to get latest height: %w", err)
			}
			return latestHeight, nil
		case "pending":
			// For now, treat pending as latest
			latestHeight, err := h.storage.GetLatestHeight(context.Background())
			if err != nil && err != port.ErrNotFound {
				return 0, fmt.Errorf("failed to get latest height: %w", err)
			}
			return latestHeight, nil
		default:
			// Try parsing as hex
			if len(v) > 2 && v[:2] == "0x" {
				var blockNum uint64
				if _, err := fmt.Sscanf(v, "0x%x", &blockNum); err != nil {
					return 0, inputError{fmt.Errorf("invalid block number format: %s", v)}
				}
				return blockNum, nil
			}
			// Try parsing as decimal
			var blockNum uint64
			if _, err := fmt.Sscanf(v, "%d", &blockNum); err != nil {
				return 0, inputError{fmt.Errorf("invalid block number format: %s", v)}
			}
			return blockNum, nil
		}
	case float64:
		return uint64(v), nil
	default:
		return 0, inputError{fmt.Errorf("invalid block number type: %T", blockParam)}
	}
}

// encodeLogs writes logs in the form of the protocol of the call. The
// version 2 form has no decoded arguments, whatever decode says.
func (h *Handler) encodeLogs(ctx context.Context, logs []*model.Log, decode bool) (interface{}, *Error) {
	if callProtocol(ctx) == ProtocolV2 {
		result := make([]json.RawMessage, len(logs))
		for i, log := range logs {
			encoded, err := jsonv2.Log(log)
			if err != nil {
				return nil, InternalFailure(ctx, h.logger, "failed to encode log", err)
			}
			result[i] = encoded
		}
		return result, nil
	}
	result := make([]interface{}, len(logs))
	for i, log := range logs {
		result[i] = h.logToJSONWithDecode(log, decode)
	}
	return result, nil
}

// logToJSONWithDecode converts a log to JSON-friendly format with optional decoding
func (h *Handler) logToJSONWithDecode(log *model.Log, decode bool) map[string]interface{} {
	topics := make([]interface{}, len(log.Topics))
	for i, topic := range log.Topics {
		topics[i] = topic.Hex()
	}

	result := map[string]interface{}{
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

	// Optionally decode the log if ABI is available
	if decode && h.abiDecoder.HasABI(log.Address) {
		decoded, err := h.abiDecoder.DecodeLog(gethconv.LogToGeth(log))
		if err == nil {
			result["decoded"] = map[string]interface{}{
				"eventName": decoded.EventName,
				"args":      decoded.Args,
			}
		}
		// Silently ignore decode errors - not all logs may be decodable
	}

	return result
}

// logFilterFields are the members of a log filter object, without blockHash.
func logFilterFields() []ParamDescriptor {
	block := func(name string) ParamDescriptor {
		return ParamDescriptor{Name: name, Type: ParamNumeric, Pattern: patternBlockNumber,
			Description: "a number, a numeric string, earliest, latest or pending"}
	}
	// The bounds are those of validateLogFilterSize.
	address := ParamDescriptor{Name: "address", Type: ParamStringOrArray, MaxItems: maxLogFilterAddresses}
	position := ParamDescriptor{Type: ParamStringOrArray, Nullable: true, MaxItems: maxLogFilterTopicValues,
		Items: &ParamDescriptor{Type: ParamHash}}
	topics := ParamDescriptor{Name: "topics", Type: ParamArray, MaxItems: maxLogFilterTopics}
	return []ParamDescriptor{
		block("fromBlock"),
		block("toBlock"),
		described(each(address, optional("", ParamAddress)), "an address or a list of addresses"),
		described(each(topics, position), "by topic position: null for any, a hash, or a list of hashes"),
		{Name: "decode", Type: ParamBoolean, Description: "add the arguments decoded with a stored ABI"},
	}
}

// logSpecs describes the methods of this file.
func logSpecs() []Spec {
	return []Spec{
		{Name: "eth_getLogs", Summary: "Returns the logs that match a filter.",
			Params: []ParamDescriptor{{Name: "filter", Type: ParamObject, Required: true,
				Fields: append(logFilterFields(), ParamDescriptor{Name: "blockHash", Type: ParamHash,
					Description: "not together with fromBlock or toBlock"})}},
			ParamStructure: ParamsByPosition, Access: AccessRead, builtin: (*Handler).ethGetLogs},
	}
}
