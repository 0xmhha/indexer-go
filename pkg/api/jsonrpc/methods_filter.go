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
		fromBlock, err := h.parseBlockNumber(ctx, filterParam.FromBlock)
		if err != nil {
			return nil, failure(ctx, h.logger, InvalidParams, "invalid fromBlock", err)
		}
		filter.FromBlock = fromBlock
	} else {
		// Default to latest
		latestHeight, err := h.storage.GetLatestHeight(ctx)
		if err != nil && err != port.ErrNotFound {
			return nil, InternalFailure(ctx, h.logger, "failed to get latest height", err)
		}
		filter.FromBlock = latestHeight
	}

	// Parse toBlock (default to "latest" for filters)
	if filterParam.ToBlock != nil {
		toBlock, err := h.parseBlockNumber(ctx, filterParam.ToBlock)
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

	// Check if decoding is requested
	decode := false
	if filterParam.Decode != nil {
		decode = *filterParam.Decode
	}

	return h.installLogFilter(ctx, filter, decode)
}

// installLogFilter creates a log filter whose changes begin after the latest
// indexed block, and returns its id.
func (h *Handler) installLogFilter(ctx context.Context, filter *port.LogFilter, decode bool) (interface{}, *Error) {
	// Get current block height for the filter's starting point
	latestHeight, err := h.storage.GetLatestHeight(ctx)
	if err != nil && err != port.ErrNotFound {
		return nil, InternalFailure(ctx, h.logger, "failed to get latest height", err)
	}

	// Read first and create last: a filter whose id is not answered must not
	// stay behind.
	hash := h.pollHash(ctx, latestHeight)
	if rpcErr := h.stillWanted(ctx); rpcErr != nil {
		return nil, rpcErr
	}
	filterID, rpcErr := h.newFilter(ctx, LogFilterType, filter, latestHeight, decode)
	if rpcErr != nil {
		return nil, rpcErr
	}
	h.filterManager.SetPollPoint(filterID, latestHeight, hash)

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
		return nil, InternalFailure(ctx, h.logger, "failed to get latest height", err)
	}

	hash := h.pollHash(ctx, latestHeight)
	if rpcErr := h.stillWanted(ctx); rpcErr != nil {
		return nil, rpcErr
	}
	// Create block filter (decode=false since block filters don't return logs)
	filterID, rpcErr := h.newFilter(ctx, BlockFilterType, nil, latestHeight, false)
	if rpcErr != nil {
		return nil, rpcErr
	}
	h.filterManager.SetPollPoint(filterID, latestHeight, hash)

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
		return nil, InternalFailure(ctx, h.logger, "failed to get latest height", err)
	}

	if rpcErr := h.stillWanted(ctx); rpcErr != nil {
		return nil, rpcErr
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

	return h.filterChanges(ctx, p[0], p[0])
}

// filterChanges polls a filter; shown is how an error names its id.
func (h *Handler) filterChanges(ctx context.Context, filterID, shown string) (interface{}, *Error) {
	filter, exists := h.filterManager.GetFilter(filterID)
	if !exists {
		return nil, errFilterNotFound(shown)
	}

	switch filter.Type {
	case LogFilterType:
		// Get new logs since last poll
		logs, currentHeight, currentHash, err := h.filterManager.GetLogsSinceLastPoll(ctx, h.storage, filterID)
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to get logs", err, zap.String("filterID", filterID))
		}

		// Convert logs to JSON format with decode setting from filter
		result, rpcErr := h.encodeLogs(ctx, logs, filter.Decode)
		if rpcErr != nil {
			return nil, rpcErr
		}

		// Record the block the poll read up to, once the changes are to be
		// answered.
		if rpcErr := h.stillWanted(ctx); rpcErr != nil {
			return nil, rpcErr
		}
		h.filterManager.SetPollPoint(filterID, currentHeight, currentHash)

		h.logger.Debug("got filter changes",
			zap.String("filterID", filterID),
			zap.String("type", "log"),
			zap.Int("count", len(logs)),
			zap.Bool("decode", filter.Decode),
		)

		return result, nil

	case BlockFilterType:
		// Get new block hashes since last poll
		hashes, currentHeight, currentHash, err := h.filterManager.GetBlockHashesSinceLastPoll(ctx, h.storage, filterID)
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to get block hashes", err, zap.String("filterID", filterID))
		}

		// Record the block the poll read up to, once the changes are to be
		// answered.
		if rpcErr := h.stillWanted(ctx); rpcErr != nil {
			return nil, rpcErr
		}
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
			return nil, InternalFailure(ctx, h.logger, "failed to get pending transactions", err, zap.String("filterID", filterID))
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

	return h.filterLogs(ctx, p[0], p[0])
}

// filterLogs returns every log a log filter matches; shown is how an error
// names its id.
func (h *Handler) filterLogs(ctx context.Context, filterID, shown string) (interface{}, *Error) {
	filter, exists := h.filterManager.GetFilter(filterID)
	if !exists {
		return nil, errFilterNotFound(shown)
	}

	if filter.Type != LogFilterType {
		const notLogs = "filter is not a log filter"
		if callProtocol(ctx) == ProtocolV2 {
			return nil, invalidParams(notLogs)
		}
		return nil, NewError(InvalidParams, notLogs, nil)
	}

	// Get all logs matching the filter (not just changes)
	read := h.getLogsBounded
	if callProtocol(ctx) == ProtocolV2 {
		read = h.logsInRange
	}
	logs, rpcErr := read(ctx, filter.LogFilter)
	if rpcErr != nil {
		return nil, rpcErr
	}

	// Convert logs to JSON format with decode setting from filter
	result, rpcErr := h.encodeLogs(ctx, logs, filter.Decode)
	if rpcErr != nil {
		return nil, rpcErr
	}

	h.logger.Debug("got filter logs",
		zap.String("filterID", filterID),
		zap.Int("count", len(logs)),
		zap.Bool("decode", filter.Decode),
	)

	return result, nil
}

// errFilterNotFound names the id the caller sent.
func errFilterNotFound(filterID string) *Error {
	return NewError(FilterNotFound, fmt.Sprintf("filter %s not found", filterID), nil)
}

// pollHash returns the hash of the canonical block at height, which a poll
// point records so that a later poll can tell whether a reorganization removed
// the block. It is zero when the block cannot be read.
func (h *Handler) pollHash(ctx context.Context, height uint64) common.Hash {
	var hash common.Hash
	if b, err := h.storage.GetBlock(ctx, height); err == nil {
		hash = b.Hash
	}
	return hash
}

// stillWanted returns an error when ctx has ended, so that a method changes no
// filter for an answer that is not going to be read.
func (h *Handler) stillWanted(ctx context.Context) *Error {
	if err := ctx.Err(); err != nil {
		return InternalFailure(ctx, h.logger, "request canceled", err)
	}
	return nil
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
// memory, so the methods that change them only read the store. Those change a
// filter as their last step and keep a late answer.
func filterSpecs() []Spec {
	// An empty id is not malformed: it names no filter.
	filterID := []ParamDescriptor{{Name: "filterId", Type: ParamString, Required: true, MayBeEmpty: true}}
	return []Spec{
		{Name: "eth_newFilter", Summary: "Creates a log filter.",
			Params:         []ParamDescriptor{{Name: "filter", Type: ParamObject, Required: true, Fields: logFilterFields()}},
			ParamStructure: ParamsByPosition, Access: AccessRead, keepsLateAnswer: true, builtin: (*Handler).ethNewFilter},
		{Name: "eth_newBlockFilter", Summary: "Creates a filter of new blocks.",
			ParamStructure: ParamsNone, Access: AccessRead, Protocols: Protocols(), keepsLateAnswer: true, builtin: (*Handler).ethNewBlockFilter, Result: &ResultSchema{Type: ResultString}},
		{Name: "eth_newPendingTransactionFilter", Summary: "Creates a filter of pending transactions.",
			ParamStructure: ParamsNone, Access: AccessRead, keepsLateAnswer: true, builtin: (*Handler).ethNewPendingTransactionFilter},
		{Name: "eth_uninstallFilter", Summary: "Removes a filter.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, keepsLateAnswer: true, builtin: (*Handler).ethUninstallFilter},
		{Name: "eth_getFilterChanges", Summary: "Returns what a filter matched since the last poll.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, keepsLateAnswer: true, builtin: (*Handler).ethGetFilterChanges},
		{Name: "eth_getFilterLogs", Summary: "Returns every log a log filter matches.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, builtin: (*Handler).ethGetFilterLogs},
	}
}
