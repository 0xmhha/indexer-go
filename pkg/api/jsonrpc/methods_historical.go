package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"
)

// getBlocksByTimeRange returns blocks within a time range
func (h *Handler) getBlocksByTimeRange(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		FromTime interface{} `json:"fromTime"`
		ToTime   interface{} `json:"toTime"`
		Limit    *int        `json:"limit,omitempty"`
		Offset   *int        `json:"offset,omitempty"`
		After    string      `json:"after,omitempty"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.FromTime == nil {
		return nil, NewError(InvalidParams, "missing required parameter: fromTime", nil)
	}
	if p.ToTime == nil {
		return nil, NewError(InvalidParams, "missing required parameter: toTime", nil)
	}

	// Parse fromTime
	var fromTime uint64
	switch v := p.FromTime.(type) {
	case float64:
		fromTime = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 0, 64)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid fromTime format", err.Error())
		}
		fromTime = num
	default:
		return nil, NewError(InvalidParams, "fromTime must be a string or number", nil)
	}

	// Parse toTime
	var toTime uint64
	switch v := p.ToTime.(type) {
	case float64:
		toTime = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 0, 64)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid toTime format", err.Error())
		}
		toTime = num
	default:
		return nil, NewError(InvalidParams, "toTime must be a string or number", nil)
	}

	// Parse pagination
	limit := constants.DefaultPaginationLimit
	offset := 0
	if p.Limit != nil && *p.Limit > 0 {
		limit = *p.Limit
		if limit > constants.DefaultMaxPaginationLimit {
			limit = constants.DefaultMaxPaginationLimit
		}
	}
	if p.Offset != nil && *p.Offset >= 0 {
		offset = *p.Offset
	}

	histStorage := h.storage

	page := port.Page{After: p.After, Limit: limit, Offset: offset}
	blocks, next, err := histStorage.GetBlocksByTimeRange(ctx, fromTime, toTime, page)
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, NewError(InvalidParams, "invalid pagination cursor", nil)
		}
		h.logger.Error("failed to get blocks by time range",
			zap.Uint64("fromTime", fromTime),
			zap.Uint64("toTime", toTime),
			zap.Error(err))
		return nil, NewError(InternalError, "failed to get blocks", err.Error())
	}

	// Convert blocks to JSON
	nodes := make([]interface{}, len(blocks))
	for i, block := range blocks {
		nodes[i] = h.blockToJSON(block)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(blocks),
		"pageInfo":   historicalPageInfo(page, next),
		"nextCursor": historicalNextCursor(next),
	}, nil
}

// getBlockByTimestamp returns the block closest to a timestamp
func (h *Handler) getBlockByTimestamp(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Timestamp interface{} `json:"timestamp"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Timestamp == nil {
		return nil, NewError(InvalidParams, "missing required parameter: timestamp", nil)
	}

	// Parse timestamp
	var timestamp uint64
	switch v := p.Timestamp.(type) {
	case float64:
		timestamp = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 0, 64)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid timestamp format", err.Error())
		}
		timestamp = num
	default:
		return nil, NewError(InvalidParams, "timestamp must be a string or number", nil)
	}

	histStorage := h.storage

	block, err := histStorage.GetBlockByTimestamp(ctx, timestamp)
	if err != nil {
		if err == port.ErrNotFound {
			return nil, NewError(InternalError, "block not found", nil)
		}
		h.logger.Error("failed to get block by timestamp",
			zap.Uint64("timestamp", timestamp),
			zap.Error(err))
		return nil, NewError(InternalError, "failed to get block", err.Error())
	}

	return h.blockToJSON(block), nil
}

// getTransactionsByAddressFiltered returns filtered transactions for an address
func (h *Handler) getTransactionsByAddressFiltered(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Address string                 `json:"address"`
		Filter  map[string]interface{} `json:"filter"`
		Limit   *int                   `json:"limit,omitempty"`
		Offset  *int                   `json:"offset,omitempty"`
		After   string                 `json:"after,omitempty"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Address == "" {
		return nil, NewError(InvalidParams, "missing required parameter: address", nil)
	}
	if p.Filter == nil {
		return nil, NewError(InvalidParams, "missing required parameter: filter", nil)
	}

	address := common.HexToAddress(p.Address)

	// Parse filter
	filter, parseErr := parseTransactionFilter(p.Filter)
	if parseErr != nil {
		return nil, NewError(InvalidParams, "invalid filter", parseErr.Error())
	}

	// Parse pagination
	limit := constants.DefaultPaginationLimit
	offset := 0
	if p.Limit != nil && *p.Limit > 0 {
		limit = *p.Limit
		if limit > constants.DefaultMaxPaginationLimit {
			limit = constants.DefaultMaxPaginationLimit
		}
	}
	if p.Offset != nil && *p.Offset >= 0 {
		offset = *p.Offset
	}

	histStorage := h.storage

	page := port.Page{After: p.After, Limit: limit, Offset: offset}
	txsWithReceipts, next, err := histStorage.GetTransactionsByAddressFiltered(ctx, address, filter, page)
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, NewError(InvalidParams, "invalid pagination cursor", nil)
		}
		h.logger.Error("failed to get filtered transactions",
			zap.String("address", p.Address),
			zap.Error(err))
		return nil, NewError(InternalError, "failed to get transactions", err.Error())
	}

	// Convert to JSON
	nodes := make([]interface{}, len(txsWithReceipts))
	for i, txr := range txsWithReceipts {
		txJSON := h.transactionToJSON(txr.Transaction, txr.Location)
		if txr.Receipt != nil {
			txJSON["receipt"] = h.receiptToJSON(gethconv.ReceiptToGeth(txr.Receipt))
		}
		nodes[i] = txJSON
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(txsWithReceipts),
		"pageInfo":   historicalPageInfo(page, next),
		"nextCursor": historicalNextCursor(next),
	}, nil
}

// getAddressBalance returns address balance at a specific block
func (h *Handler) getAddressBalance(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Address     string      `json:"address"`
		BlockNumber interface{} `json:"blockNumber,omitempty"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Address == "" {
		return nil, NewError(InvalidParams, "missing required parameter: address", nil)
	}

	address := common.HexToAddress(p.Address)

	// Parse block number (optional, defaults to 0 for latest)
	var blockNumber uint64 = 0
	if p.BlockNumber != nil {
		switch v := p.BlockNumber.(type) {
		case float64:
			blockNumber = uint64(v)
		case string:
			num, err := strconv.ParseUint(v, 0, 64)
			if err != nil {
				return nil, NewError(InvalidParams, "invalid blockNumber format", err.Error())
			}
			blockNumber = num
		default:
			return nil, NewError(InvalidParams, "blockNumber must be a string or number", nil)
		}
	}

	histStorage := h.storage

	balance, err := histStorage.GetAddressBalance(ctx, address, blockNumber)
	if err != nil {
		h.logger.Error("failed to get address balance",
			zap.String("address", p.Address),
			zap.Uint64("blockNumber", blockNumber),
			zap.Error(err))
		return nil, NewError(InternalError, "failed to get balance", err.Error())
	}

	return map[string]interface{}{
		"balance": fmt.Sprintf("0x%x", balance),
	}, nil
}

// getBalanceHistory returns balance history for an address
func (h *Handler) getBalanceHistory(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Address   string      `json:"address"`
		FromBlock interface{} `json:"fromBlock"`
		ToBlock   interface{} `json:"toBlock"`
		Limit     *int        `json:"limit,omitempty"`
		Offset    *int        `json:"offset,omitempty"`
		After     string      `json:"after,omitempty"`
	}

	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if p.Address == "" {
		return nil, NewError(InvalidParams, "missing required parameter: address", nil)
	}
	if p.FromBlock == nil {
		return nil, NewError(InvalidParams, "missing required parameter: fromBlock", nil)
	}
	if p.ToBlock == nil {
		return nil, NewError(InvalidParams, "missing required parameter: toBlock", nil)
	}

	address := common.HexToAddress(p.Address)

	// Parse fromBlock
	var fromBlock uint64
	switch v := p.FromBlock.(type) {
	case float64:
		fromBlock = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 0, 64)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid fromBlock format", err.Error())
		}
		fromBlock = num
	default:
		return nil, NewError(InvalidParams, "fromBlock must be a string or number", nil)
	}

	// Parse toBlock
	var toBlock uint64
	switch v := p.ToBlock.(type) {
	case float64:
		toBlock = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 0, 64)
		if err != nil {
			return nil, NewError(InvalidParams, "invalid toBlock format", err.Error())
		}
		toBlock = num
	default:
		return nil, NewError(InvalidParams, "toBlock must be a string or number", nil)
	}

	// Parse pagination
	limit := constants.DefaultPaginationLimit
	offset := 0
	if p.Limit != nil && *p.Limit > 0 {
		limit = *p.Limit
		if limit > constants.DefaultMaxPaginationLimit {
			limit = constants.DefaultMaxPaginationLimit
		}
	}
	if p.Offset != nil && *p.Offset >= 0 {
		offset = *p.Offset
	}

	histStorage := h.storage

	page := port.Page{After: p.After, Limit: limit, Offset: offset}
	snapshots, next, err := histStorage.GetBalanceHistory(ctx, address, fromBlock, toBlock, page)
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, NewError(InvalidParams, "invalid pagination cursor", nil)
		}
		h.logger.Error("failed to get balance history",
			zap.String("address", p.Address),
			zap.Uint64("fromBlock", fromBlock),
			zap.Uint64("toBlock", toBlock),
			zap.Error(err))
		return nil, NewError(InternalError, "failed to get balance history", err.Error())
	}

	// Convert snapshots to JSON
	nodes := make([]interface{}, len(snapshots))
	for i, snapshot := range snapshots {
		node := map[string]interface{}{
			"blockNumber": fmt.Sprintf("0x%x", snapshot.BlockNumber),
			"balance":     fmt.Sprintf("0x%x", snapshot.Balance),
		}

		// Handle signed delta
		if snapshot.Delta.Sign() < 0 {
			node["delta"] = fmt.Sprintf("-0x%x", new(big.Int).Abs(snapshot.Delta))
		} else {
			node["delta"] = fmt.Sprintf("0x%x", snapshot.Delta)
		}

		// Only include transactionHash if non-zero
		if snapshot.TxHash != (common.Hash{}) {
			node["transactionHash"] = snapshot.TxHash.Hex()
		} else {
			node["transactionHash"] = nil
		}

		nodes[i] = node
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(snapshots),
		"pageInfo":   historicalPageInfo(page, next),
		"nextCursor": historicalNextCursor(next),
	}, nil
}

// getBlockCount returns total block count
func (h *Handler) getBlockCount(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	histStorage := h.storage

	count, err := histStorage.GetBlockCount(ctx)
	if err != nil {
		h.logger.Error("failed to get block count", zap.Error(err))
		return nil, NewError(InternalError, "failed to get block count", err.Error())
	}

	return map[string]interface{}{
		"count": fmt.Sprintf("0x%x", count),
	}, nil
}

// getTransactionCount returns total transaction count
func (h *Handler) getTransactionCount(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	histStorage := h.storage

	count, err := histStorage.GetTransactionCount(ctx)
	if err != nil {
		h.logger.Error("failed to get transaction count", zap.Error(err))
		return nil, NewError(InternalError, "failed to get transaction count", err.Error())
	}

	return map[string]interface{}{
		"count": fmt.Sprintf("0x%x", count),
	}, nil
}

// parseTransactionFilter parses filter parameters to port.TransactionFilter
func parseTransactionFilter(filter map[string]interface{}) (*port.TransactionFilter, error) {
	result := &port.TransactionFilter{
		TxType:      port.TxTypeAll,
		SuccessOnly: false,
	}

	// Parse fromBlock (required)
	fromBlockVal, ok := filter["fromBlock"]
	if !ok {
		return nil, fmt.Errorf("fromBlock is required")
	}
	switch v := fromBlockVal.(type) {
	case float64:
		result.FromBlock = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid fromBlock: %w", err)
		}
		result.FromBlock = num
	default:
		return nil, fmt.Errorf("fromBlock must be a string or number")
	}

	// Parse toBlock (required)
	toBlockVal, ok := filter["toBlock"]
	if !ok {
		return nil, fmt.Errorf("toBlock is required")
	}
	switch v := toBlockVal.(type) {
	case float64:
		result.ToBlock = uint64(v)
	case string:
		num, err := strconv.ParseUint(v, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid toBlock: %w", err)
		}
		result.ToBlock = num
	default:
		return nil, fmt.Errorf("toBlock must be a string or number")
	}

	// Parse optional minValue
	if minValueVal, ok := filter["minValue"]; ok {
		switch v := minValueVal.(type) {
		case string:
			minValue, success := new(big.Int).SetString(v, 0)
			if !success {
				return nil, fmt.Errorf("invalid minValue format")
			}
			result.MinValue = minValue
		default:
			return nil, fmt.Errorf("minValue must be a string")
		}
	}

	// Parse optional maxValue
	if maxValueVal, ok := filter["maxValue"]; ok {
		switch v := maxValueVal.(type) {
		case string:
			maxValue, success := new(big.Int).SetString(v, 0)
			if !success {
				return nil, fmt.Errorf("invalid maxValue format")
			}
			result.MaxValue = maxValue
		default:
			return nil, fmt.Errorf("maxValue must be a string")
		}
	}

	// Parse optional txType
	if txTypeVal, ok := filter["txType"]; ok {
		switch v := txTypeVal.(type) {
		case float64:
			result.TxType = port.TransactionType(int(v))
		default:
			return nil, fmt.Errorf("txType must be a number")
		}
	}

	// Parse optional successOnly
	if successOnlyVal, ok := filter["successOnly"]; ok {
		if b, ok := successOnlyVal.(bool); ok {
			result.SuccessOnly = b
		} else {
			return nil, fmt.Errorf("successOnly must be a boolean")
		}
	}

	return result, nil
}

// historicalPageInfo returns the pageInfo of a page read with page that
// returned the cursor next.
func historicalPageInfo(page port.Page, next string) map[string]interface{} {
	return map[string]interface{}{
		"hasNextPage":     next != "",
		"hasPreviousPage": page.After != "" || page.Offset > 0,
	}
}

// historicalNextCursor returns the "nextCursor" result field: the cursor
// that continues after a page (pass it as "after"), or nil after the last
// page.
func historicalNextCursor(next string) interface{} {
	if next == "" {
		return nil
	}
	return next
}

// historicalSpecs describes the methods of this file.
func historicalSpecs() []Spec {
	address := required("address", ParamAddress)
	number := func(p ParamDescriptor) ParamDescriptor {
		return described(patterned(p, patternNumberAnyBase), "a number, or a string holding one (0x for hex)")
	}
	return []Spec{
		{Name: "getBlocksByTimeRange", Summary: "Returns the blocks of a time range.",
			Params:         pageParams(number(required("fromTime", ParamNumeric)), number(required("toTime", ParamNumeric))),
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getBlocksByTimeRange},
		{Name: "getBlockByTimestamp", Summary: "Returns the block closest to a timestamp.",
			Params:         []ParamDescriptor{number(required("timestamp", ParamNumeric))},
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getBlockByTimestamp},
		{Name: "getTransactionsByAddressFiltered", Summary: "Returns the transactions of an address that match a filter.",
			Params: pageParams(address, ParamDescriptor{Name: "filter", Type: ParamObject, Required: true,
				Fields: []ParamDescriptor{
					number(required("fromBlock", ParamNumeric)),
					number(required("toBlock", ParamNumeric)),
					patterned(optional("minValue", ParamString), patternBigAnyBase),
					patterned(optional("maxValue", ParamString), patternBigAnyBase),
					optional("txType", ParamInteger),
					optional("successOnly", ParamBoolean),
				}}),
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getTransactionsByAddressFiltered},
		{Name: "getAddressBalance", Summary: "Returns the balance of an address at a block.",
			Params:         []ParamDescriptor{address, number(optional("blockNumber", ParamNumeric))},
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getAddressBalance},
		{Name: "getBalanceHistory", Summary: "Returns the balance changes of an address in a block range.",
			Params:         pageParams(address, number(required("fromBlock", ParamNumeric)), number(required("toBlock", ParamNumeric))),
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getBalanceHistory},
		{Name: "getBlockCount", Summary: "Returns the number of indexed blocks.",
			ParamStructure: ParamsNone, Access: AccessRead, builtin: (*Handler).getBlockCount},
		{Name: "getTransactionCount", Summary: "Returns the number of indexed transactions.",
			ParamStructure: ParamsNone, Access: AccessRead, builtin: (*Handler).getTransactionCount},
	}
}
