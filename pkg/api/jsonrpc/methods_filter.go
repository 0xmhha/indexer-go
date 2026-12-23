package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"
)

// eth_newFilter creates a new log filter
// https://ethereum.org/en/developers/docs/apis/json-rpc/#eth_newfilter
func (h *Handler) ethNewFilter(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p []struct {
		FromBlock interface{}   `json:"fromBlock,omitempty"`
		ToBlock   interface{}   `json:"toBlock,omitempty"`
		Address   interface{}   `json:"address,omitempty"`
		Topics    []interface{} `json:"topics,omitempty"`
		Decode    *bool         `json:"decode,omitempty"` // Optional: decode logs using ABI
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if len(p) == 0 {
		return nil, NewError(InvalidParams, "missing filter parameter", nil)
	}

	filterParam := p[0]

	// Build filter
	filter := &port.LogFilter{}

	// Parse fromBlock
	if filterParam.FromBlock != nil {
		fromBlock, err := h.parseBlockNumber(filterParam.FromBlock)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid fromBlock", err.Error())
		}
		filter.FromBlock = fromBlock
	} else {
		// Default to latest
		latestHeight, err := h.storage.GetLatestHeight(ctx)
		if err != nil && err != port.ErrNotFound {
			h.logger.Error("failed to get latest height", zap.Error(err))
			return nil, NewError(InternalError, "failed to get latest height", err.Error())
		}
		filter.FromBlock = latestHeight
	}

	// Parse toBlock (default to "latest" for filters)
	if filterParam.ToBlock != nil {
		toBlock, err := h.parseBlockNumber(filterParam.ToBlock)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid toBlock", err.Error())
		}
		filter.ToBlock = toBlock
	} else {
		// Default to latest
		latestHeight, err := h.storage.GetLatestHeight(ctx)
		if err != nil && err != port.ErrNotFound {
			h.logger.Error("failed to get latest height", zap.Error(err))
			return nil, NewError(InternalError, "failed to get latest height", err.Error())
		}
		filter.ToBlock = latestHeight
	}

	// An explicit range that ends before it starts is refused, as go-ethereum
	// does (a ToBlock of 0 is open-ended).
	if filterParam.FromBlock != nil && filterParam.ToBlock != nil && filter.ToBlock != 0 && filter.FromBlock > filter.ToBlock {
		return nil, errInvalidBlockRange()
	}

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

	// Get current block height for the filter's starting point
	latestHeight, err := h.storage.GetLatestHeight(ctx)
	if err != nil && err != port.ErrNotFound {
		h.logger.Error("failed to get latest height", zap.Error(err))
		return nil, NewError(InternalError, "failed to get latest height", err.Error())
	}

	// Check if decoding is requested
	decode := false
	if filterParam.Decode != nil {
		decode = *filterParam.Decode
	}

	// Create filter
	filterID, rpcErr := h.newFilter(ctx, LogFilterType, filter, latestHeight, decode)
	if rpcErr != nil {
		return nil, rpcErr
	}
	h.advanceFilter(ctx, filterID, latestHeight)

	h.logger.Debug("created new log filter",
		zap.String("id", filterID),
		zap.Uint64("fromBlock", filter.FromBlock),
		zap.Uint64("toBlock", filter.ToBlock),
		zap.Int("addresses", len(filter.Addresses)),
		zap.Int("topics", len(filter.Topics)),
		zap.Bool("decode", decode),
	)

	return filterID, nil
}

// eth_newBlockFilter creates a filter for new block notifications
// https://ethereum.org/en/developers/docs/apis/json-rpc/#eth_newblockfilter
func (h *Handler) ethNewBlockFilter(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	// Get current block height
	latestHeight, err := h.storage.GetLatestHeight(ctx)
	if err != nil && err != port.ErrNotFound {
		h.logger.Error("failed to get latest height", zap.Error(err))
		return nil, NewError(InternalError, "failed to get latest height", err.Error())
	}

	// Create block filter (decode=false since block filters don't return logs)
	filterID, rpcErr := h.newFilter(ctx, BlockFilterType, nil, latestHeight, false)
	if rpcErr != nil {
		return nil, rpcErr
	}
	h.advanceFilter(ctx, filterID, latestHeight)

	h.logger.Debug("created new block filter",
		zap.String("id", filterID),
		zap.Uint64("lastBlock", latestHeight),
	)

	return filterID, nil
}

// eth_newPendingTransactionFilter creates a filter for pending transactions
// https://ethereum.org/en/developers/docs/apis/json-rpc/#eth_newpendingtransactionfilter
func (h *Handler) ethNewPendingTransactionFilter(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	// Get current block height
	latestHeight, err := h.storage.GetLatestHeight(ctx)
	if err != nil && err != port.ErrNotFound {
		h.logger.Error("failed to get latest height", zap.Error(err))
		return nil, NewError(InternalError, "failed to get latest height", err.Error())
	}

	// Create pending transaction filter (decode=false since tx filters don't return logs)
	filterID, rpcErr := h.newFilter(ctx, PendingTxFilterType, nil, latestHeight, false)
	if rpcErr != nil {
		return nil, rpcErr
	}

	h.logger.Debug("created new pending transaction filter",
		zap.String("id", filterID),
	)

	return filterID, nil
}

// eth_uninstallFilter removes a filter
// https://ethereum.org/en/developers/docs/apis/json-rpc/#eth_uninstallfilter
func (h *Handler) ethUninstallFilter(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p []string
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if len(p) == 0 {
		return nil, NewError(InvalidParams, "missing filter ID", nil)
	}

	filterID := p[0]
	removed := h.filterManager.RemoveFilter(filterID)

	h.logger.Debug("uninstalled filter",
		zap.String("id", filterID),
		zap.Bool("existed", removed),
	)

	return removed, nil
}

// eth_getFilterChanges returns changes since last poll for a filter
// https://ethereum.org/en/developers/docs/apis/json-rpc/#eth_getfilterchanges
func (h *Handler) ethGetFilterChanges(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p []string
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if len(p) == 0 {
		return nil, NewError(InvalidParams, "missing filter ID", nil)
	}

	filterID := p[0]

	// Get filter
	filter, exists := h.filterManager.GetFilter(filterID)
	if !exists {
		return nil, NewError(FilterNotFound, fmt.Sprintf("filter %s not found", filterID), nil)
	}

	switch filter.Type {
	case LogFilterType:
		// Get new logs since last poll
		logs, currentHeight, currentHash, err := h.filterManager.GetLogsSinceLastPoll(ctx, h.storage, filterID)
		if err != nil {
			h.logger.Error("failed to get filter changes",
				zap.String("filterID", filterID),
				zap.Error(err),
			)
			return nil, NewError(InternalError, "failed to get logs", err.Error())
		}

		// Record the block the poll read up to
		h.filterManager.SetPollPoint(filterID, currentHeight, currentHash)

		// Convert logs to JSON format with decode setting from filter
		result := make([]interface{}, len(logs))
		for i, log := range logs {
			result[i] = h.logToJSONWithDecode(log, filter.Decode)
		}

		h.logger.Debug("got filter changes",
			zap.String("filterID", filterID),
			zap.String("type", "log"),
			zap.Int("count", len(result)),
			zap.Bool("decode", filter.Decode),
		)

		return result, nil

	case BlockFilterType:
		// Get new block hashes since last poll
		hashes, currentHeight, currentHash, err := h.filterManager.GetBlockHashesSinceLastPoll(ctx, h.storage, filterID)
		if err != nil {
			h.logger.Error("failed to get filter changes",
				zap.String("filterID", filterID),
				zap.Error(err),
			)
			return nil, NewError(InternalError, "failed to get block hashes", err.Error())
		}

		// Record the block the poll read up to
		h.filterManager.SetPollPoint(filterID, currentHeight, currentHash)

		// Convert to hex strings
		result := make([]string, len(hashes))
		for i, hash := range hashes {
			result[i] = hash.Hex()
		}

		h.logger.Debug("got filter changes",
			zap.String("filterID", filterID),
			zap.String("type", "block"),
			zap.Int("count", len(result)),
		)

		return result, nil

	case PendingTxFilterType:
		// Get new pending transactions since last poll
		txHashes, err := h.filterManager.GetPendingTransactionsSinceLastPoll(ctx, h.storage, filterID)
		if err != nil {
			h.logger.Error("failed to get filter changes",
				zap.String("filterID", filterID),
				zap.Error(err),
			)
			return nil, NewError(InternalError, "failed to get pending transactions", err.Error())
		}

		// Convert to hex strings
		result := make([]string, len(txHashes))
		for i, hash := range txHashes {
			result[i] = hash.Hex()
		}

		h.logger.Debug("got filter changes",
			zap.String("filterID", filterID),
			zap.String("type", "pendingTx"),
			zap.Int("count", len(result)),
		)

		return result, nil

	default:
		return nil, NewError(InternalError, "unknown filter type", nil)
	}
}

// eth_getFilterLogs returns all logs matching a filter
// https://ethereum.org/en/developers/docs/apis/json-rpc/#eth_getfilterlogs
func (h *Handler) ethGetFilterLogs(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p []string
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if len(p) == 0 {
		return nil, NewError(InvalidParams, "missing filter ID", nil)
	}

	filterID := p[0]

	// Get filter
	filter, exists := h.filterManager.GetFilter(filterID)
	if !exists {
		return nil, NewError(FilterNotFound, fmt.Sprintf("filter %s not found", filterID), nil)
	}

	if filter.Type != LogFilterType {
		return nil, NewError(InvalidParams, "filter is not a log filter", nil)
	}

	// Get all logs matching the filter (not just changes)
	logs, rpcErr := h.getLogsBounded(ctx, filter.LogFilter)
	if rpcErr != nil {
		return nil, rpcErr
	}

	// Convert logs to JSON format with decode setting from filter
	result := make([]interface{}, len(logs))
	for i, log := range logs {
		result[i] = h.logToJSONWithDecode(log, filter.Decode)
	}

	h.logger.Debug("got filter logs",
		zap.String("filterID", filterID),
		zap.Int("count", len(result)),
		zap.Bool("decode", filter.Decode),
	)

	return result, nil
}

// advanceFilter records that a log or block filter has seen the canonical
// chain up to height, with the block's hash so a later poll can tell
// whether a reorganization removed it.
func (h *Handler) advanceFilter(ctx context.Context, id string, height uint64) {
	var hash common.Hash
	if b, err := h.storage.GetBlock(ctx, height); err == nil {
		hash = b.Hash
	}
	h.filterManager.SetPollPoint(id, height, hash)
}

// newFilter creates a filter owned by the request's client (the address
// ClientIP put in ctx; one shared bucket when there is none), turning the manager's errors into JSON-RPC errors.
func (h *Handler) newFilter(ctx context.Context, t FilterType, lf *port.LogFilter, lastBlock uint64, decode bool) (string, *Error) {
	client, ok := middleware.ClientAddrFrom(ctx)
	if !ok {
		client = fallbackClient
	}
	id, err := h.filterManager.NewFilterForClient(client, t, lf, lastBlock, decode)
	if errors.Is(err, ErrTooManyClientFilters) {
		return "", NewError(LimitExceeded, fmt.Sprintf("too many active filters for this client (max %d per client); uninstall filters you no longer poll", h.filterManager.MaxFiltersPerClient()), nil)
	}
	if errors.Is(err, ErrTooManyFilters) {
		return "", NewError(LimitExceeded, "too many active filters", nil)
	}
	if err != nil {
		h.logger.Error("failed to create filter", zap.Error(err))
		return "", NewError(InternalError, "failed to create filter", nil)
	}
	return id, nil
}

// filterSpecs describes the methods of this file. Filters are kept in
// memory, so the methods that change them only read the store.
func filterSpecs() []Spec {
	// An empty id is not malformed: it names no filter.
	filterID := []ParamDescriptor{{Name: "filterId", Type: ParamString, Required: true, MayBeEmpty: true}}
	return []Spec{
		{Name: "eth_newFilter", Summary: "Creates a log filter.",
			Params:         []ParamDescriptor{{Name: "filter", Type: ParamObject, Required: true, Fields: logFilterFields()}},
			ParamStructure: ParamsByPosition, Access: AccessRead, builtin: (*Handler).ethNewFilter},
		{Name: "eth_newBlockFilter", Summary: "Creates a filter of new blocks.",
			ParamStructure: ParamsNone, Access: AccessRead, builtin: (*Handler).ethNewBlockFilter},
		{Name: "eth_newPendingTransactionFilter", Summary: "Creates a filter of pending transactions.",
			ParamStructure: ParamsNone, Access: AccessRead, builtin: (*Handler).ethNewPendingTransactionFilter},
		{Name: "eth_uninstallFilter", Summary: "Removes a filter.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, builtin: (*Handler).ethUninstallFilter},
		{Name: "eth_getFilterChanges", Summary: "Returns what a filter matched since the last poll.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, builtin: (*Handler).ethGetFilterChanges},
		{Name: "eth_getFilterLogs", Summary: "Returns every log a log filter matches.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, builtin: (*Handler).ethGetFilterLogs},
	}
}
