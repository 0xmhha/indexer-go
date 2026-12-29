package graphql

import (
	"context"
	"errors"
	"fmt"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// resolveBlocksByTimeRange resolves blocks within a time range
func (s *Schema) resolveBlocksByTimeRange(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	fromTimeStr, err := argRequired[string](p.Args, "fromTime", "invalid fromTime")
	if err != nil {
		return nil, err
	}

	toTimeStr, err := argRequired[string](p.Args, "toTime", "invalid toTime")
	if err != nil {
		return nil, err
	}

	fromTime, err := argUint("fromTime", fromTimeStr, "invalid fromTime format")
	if err != nil {
		return nil, err
	}

	toTime, err := argUint("toTime", toTimeStr, "invalid toTime format")
	if err != nil {
		return nil, err
	}

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	histStorage := s.storage

	blocks, next, err := histStorage.GetBlocksByTimeRange(ctx, fromTime, toTime, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get blocks by time range", err, zap.Uint64("fromTime", fromTime), zap.Uint64("toTime", toTime))
	}

	// Convert blocks to maps, read as the model for the chain's hashes
	nodes := make([]interface{}, len(blocks))
	for i, block := range blocks {
		nodes[i] = s.blockToMap(block)
	}

	// Note: totalCount represents blocks returned in this page
	// To get the true total count of blocks in the time range, we would need
	// a separate CountBlocksByTimeRange method in storage (performance optimization for future)
	totalCount := len(blocks)

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": totalCount,
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveBlockByTimestamp resolves the block closest to a timestamp
func (s *Schema) resolveBlockByTimestamp(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	timestampStr, err := argRequired[string](p.Args, "timestamp", "invalid timestamp")
	if err != nil {
		return nil, err
	}

	timestamp, err := argUint("timestamp", timestampStr, "invalid timestamp format")
	if err != nil {
		return nil, err
	}

	histStorage := s.storage

	block, err := histStorage.GetBlockByTimestamp(ctx, timestamp)
	if err != nil {
		return nil, s.resolveFailure("failed to get block by timestamp", err, zap.Uint64("timestamp", timestamp))
	}

	return s.blockToMap(block), nil
}

// resolveTransactionsByAddressFiltered resolves filtered transactions for an address
func (s *Schema) resolveTransactionsByAddressFiltered(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	// Parse filter
	filterArgs, ok := p.Args["filter"].(map[string]interface{})
	if !ok {
		return nil, refuseArgument("filter", "invalid filter")
	}

	filter, err := parseHistoricalTransactionFilter(filterArgs)
	if err != nil {
		return nil, refuseWith("failed to parse filter", err)
	}

	// Convert fromTime/toTime to block numbers (overrides fromBlock/toBlock)
	if fromTimeStr, ok := filterArgs["fromTime"].(string); ok && fromTimeStr != "" {
		if ft, ok := argBigIntLenient(fromTimeStr); ok {
			block, err := s.storage.GetBlockByTimestamp(ctx, ft.Uint64())
			if err == nil && block != nil {
				filter.FromBlock = block.Number
			}
		}
	}
	if toTimeStr, ok := filterArgs["toTime"].(string); ok && toTimeStr != "" {
		if tt, ok := argBigIntLenient(toTimeStr); ok {
			block, err := s.storage.GetBlockByTimestamp(ctx, tt.Uint64())
			if err == nil && block != nil {
				filter.ToBlock = block.Number
			}
		}
	}

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	histStorage := s.storage

	txsWithReceipts, next, err := histStorage.GetTransactionsByAddressFiltered(ctx, address, filter, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get filtered transactions", err, zap.String("address", addressStr))
	}

	// Convert to maps
	locations := make([]*port.TxLocation, len(txsWithReceipts))
	for i, txr := range txsWithReceipts {
		locations[i] = txr.Location
	}
	blockTimestamps := s.blockTimestamps(ctx, locations)
	nodes := make([]interface{}, len(txsWithReceipts))
	for i, txr := range txsWithReceipts {
		txMap := s.transactionToMap(txr.Transaction, txr.Location)
		if txr.Receipt != nil {
			txMap["receipt"] = s.receiptToMap(gethconv.ReceiptToGeth(txr.Receipt))
		}
		setBlockTimestamp(txMap, txr.Location, blockTimestamps)
		nodes[i] = txMap
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(txsWithReceipts),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveAddressBalance resolves address balance at a specific block
func (s *Schema) resolveAddressBalance(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	// Parse block number (optional, defaults to 0 for latest)
	var blockNumber uint64 = 0
	if blockNumberStr, ok := p.Args["blockNumber"].(string); ok {
		bn, err := argUint("blockNumber", blockNumberStr, "invalid blockNumber format")
		if err != nil {
			return nil, err
		}
		blockNumber = bn
	}

	histStorage := s.storage

	balance, err := histStorage.GetAddressBalance(ctx, address, blockNumber)
	if err != nil {
		return nil, s.resolveFailure("failed to get address balance", err, zap.String("address", addressStr), zap.Uint64("blockNumber", blockNumber))
	}

	return balance.String(), nil
}

// resolveBalanceHistory resolves balance history for an address
func (s *Schema) resolveBalanceHistory(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	fromBlockStr, err := argRequired[string](p.Args, "fromBlock", "invalid fromBlock")
	if err != nil {
		return nil, err
	}

	toBlockStr, err := argRequired[string](p.Args, "toBlock", "invalid toBlock")
	if err != nil {
		return nil, err
	}

	fromBlock, err := argUint("fromBlock", fromBlockStr, "invalid fromBlock format")
	if err != nil {
		return nil, err
	}

	toBlock, err := argUint("toBlock", toBlockStr, "invalid toBlock format")
	if err != nil {
		return nil, err
	}

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	histStorage := s.storage

	snapshots, next, err := histStorage.GetBalanceHistory(ctx, address, fromBlock, toBlock, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get balance history", err, zap.String("address", addressStr), zap.Uint64("fromBlock", fromBlock), zap.Uint64("toBlock", toBlock))
	}

	// Convert snapshots to maps
	nodes := make([]interface{}, len(snapshots))
	for i, snapshot := range snapshots {
		nodes[i] = map[string]interface{}{
			"blockNumber": fmt.Sprintf("%d", snapshot.BlockNumber),
			"balance":     snapshot.Balance.String(),
			"delta":       snapshot.Delta.String(),
			"transactionHash": func() interface{} {
				if snapshot.TxHash == (common.Hash{}) {
					return nil
				}
				return snapshot.TxHash.Hex()
			}(),
		}
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(snapshots),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveBlockCount resolves total block count
func (s *Schema) resolveBlockCount(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	histStorage := s.storage

	count, err := histStorage.GetBlockCount(ctx)
	if err != nil {
		return nil, s.resolveFailure("failed to get block count", err)
	}

	return fmt.Sprintf("%d", count), nil
}

// resolveTransactionCount resolves total transaction count
func (s *Schema) resolveTransactionCount(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	histStorage := s.storage

	count, err := histStorage.GetTransactionCount(ctx)
	if err != nil {
		return nil, s.resolveFailure("failed to get transaction count", err)
	}

	return fmt.Sprintf("%d", count), nil
}

// resolveTopMiners resolves the top miners by block count
func (s *Schema) resolveTopMiners(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Get limit parameter
	limit := constants.DefaultPaginationLimit
	if l, ok := p.Args["limit"].(int); ok && l > 0 {
		limit = l
		if limit > 100 {
			limit = 100
		}
	}

	// Get block range parameters (optional)
	var fromBlock, toBlock uint64
	if fb, ok := p.Args["fromBlock"].(string); ok {
		if fbInt, ok := argUintLenient(fb); ok {
			fromBlock = fbInt
		}
	}
	if tb, ok := p.Args["toBlock"].(string); ok {
		if tbInt, ok := argUintLenient(tb); ok {
			toBlock = tbInt
		}
	}

	histStorage := s.storage

	stats, err := histStorage.GetTopMiners(ctx, limit, fromBlock, toBlock)
	if err != nil {
		return nil, s.resolveFailure("failed to get top miners", err, zap.Int("limit", limit), zap.Uint64("fromBlock", fromBlock), zap.Uint64("toBlock", toBlock))
	}

	// Convert to response format
	result := make([]map[string]interface{}, len(stats))
	for i, stat := range stats {
		result[i] = map[string]interface{}{
			"address":         stat.Address.Hex(),
			"blockCount":      fmt.Sprintf("%d", stat.BlockCount),
			"lastBlockNumber": fmt.Sprintf("%d", stat.LastBlockNumber),
			"lastBlockTime":   fmt.Sprintf("%d", stat.LastBlockTime),
			"percentage":      stat.Percentage,
			"totalRewards":    stat.TotalRewards.String(),
		}
	}

	return result, nil
}

// resolveTokenBalances resolves token balances for an address
func (s *Schema) resolveTokenBalances(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	if reads := completedReads(ctx); reads != nil {
		return reads.completed(p)
	}

	// Get address parameter
	addr, err := argAddress(p.Args, "address", "invalid address", "invalid address format")
	if err != nil {
		return nil, err
	}

	// Get tokenType parameter (optional)
	tokenType := ""
	if tt, ok := p.Args["tokenType"].(string); ok {
		tokenType = tt
	}

	// Inside the snapshot of a split query the tokens only the node can
	// describe wait until the snapshot is closed.
	reads := deferredReads(ctx)
	if !s.completedByNode("tokenBalances") {
		reads = nil
	}
	var later *port.LaterTokens
	if reads != nil {
		ctx, later = port.WithLaterTokens(ctx)
	}
	balances, err := s.storage.GetTokenBalances(ctx, addr, tokenType)
	if err != nil {
		return nil, s.resolveFailure("failed to get token balances", err, zap.Any("address", p.Args["address"]), zap.String("tokenType", tokenType))
	}

	if reads != nil {
		reads.completeLater(p, func(ctx context.Context) interface{} {
			return tokenBalanceRows(describeLater(ctx, balances, later, tokenType))
		})
		return []map[string]interface{}{}, nil
	}
	return tokenBalanceRows(balances), nil
}

// describeLater describes the balances left for later and applies the type
// filter to them. It stops asking the node when ctx ends.
func describeLater(ctx context.Context, balances []port.TokenBalance, later *port.LaterTokens, tokenType string) []port.TokenBalance {
	kept := make([]port.TokenBalance, 0, len(balances))
	for _, balance := range balances {
		if later.Has(balance.ContractAddress) {
			if ctx.Err() != nil {
				break // the request ended: its answer is discarded
			}
			later.Describe(ctx, &balance)
			if tokenType != "" && tokenType != balance.TokenType {
				continue
			}
		}
		kept = append(kept, balance)
	}
	return kept
}

// tokenBalanceRows are balances as tokenBalances answers them.
func tokenBalanceRows(balances []port.TokenBalance) []map[string]interface{} {
	result := make([]map[string]interface{}, len(balances))
	for i, balance := range balances {
		r := map[string]interface{}{
			"address":   balance.ContractAddress.Hex(),
			"tokenType": balance.TokenType,
			"balance":   balance.Balance.String(),
		}

		// Add tokenId if not empty
		if balance.TokenID != "" {
			r["tokenId"] = balance.TokenID
		}

		// Add name if not empty
		if balance.Name != "" {
			r["name"] = balance.Name
		}

		// Add symbol if not empty
		if balance.Symbol != "" {
			r["symbol"] = balance.Symbol
		}

		// Add decimals if not nil
		if balance.Decimals != nil {
			r["decimals"] = *balance.Decimals
		}

		// Add metadata if not empty
		if balance.Metadata != "" {
			r["metadata"] = balance.Metadata
		}

		result[i] = r
	}

	return result
}

// parseHistoricalTransactionFilter parses GraphQL filter arguments to port.TransactionFilter
func parseHistoricalTransactionFilter(args map[string]interface{}) (*port.TransactionFilter, error) {
	filter := &port.TransactionFilter{
		TxType:      port.TxTypeAll,
		SuccessOnly: false,
	}

	// Parse fromBlock
	if fromBlockStr, ok := args["fromBlock"].(string); ok {
		fb, err := argUint("filter.fromBlock", fromBlockStr, "invalid fromBlock")
		if err != nil {
			return nil, err
		}
		filter.FromBlock = fb
	} else {
		return nil, refuseArgument("filter.fromBlock", "fromBlock is required")
	}

	// Parse toBlock
	if toBlockStr, ok := args["toBlock"].(string); ok {
		tb, err := argUint("filter.toBlock", toBlockStr, "invalid toBlock")
		if err != nil {
			return nil, err
		}
		filter.ToBlock = tb
	} else {
		return nil, refuseArgument("filter.toBlock", "toBlock is required")
	}

	// Parse optional minValue
	if minValueStr, ok := args["minValue"].(string); ok {
		minValue, err := argBigInt("filter.minValue", minValueStr, "invalid minValue format")
		if err != nil {
			return nil, err
		}
		filter.MinValue = minValue
	}

	// Parse optional maxValue
	if maxValueStr, ok := args["maxValue"].(string); ok {
		maxValue, err := argBigInt("filter.maxValue", maxValueStr, "invalid maxValue format")
		if err != nil {
			return nil, err
		}
		filter.MaxValue = maxValue
	}

	// Parse optional txType
	if txType, ok := args["txType"].(int); ok {
		filter.TxType = port.TransactionType(txType)
	}

	// Parse optional successOnly
	if successOnly, ok := args["successOnly"].(bool); ok {
		filter.SuccessOnly = successOnly
	}

	// Parse optional isFeeDelegated
	if isFeeDelegated, ok := args["isFeeDelegated"].(bool); ok {
		filter.IsFeeDelegated = &isFeeDelegated
	}

	// Parse optional methodId
	if methodId, ok := args["methodId"].(string); ok && methodId != "" {
		filter.MethodID = methodId
	}

	// Parse optional minGasUsed
	if minGasUsedStr, ok := args["minGasUsed"].(string); ok && minGasUsedStr != "" {
		if gasUsed, ok := argUintLenient(minGasUsedStr); ok {
			filter.MinGasUsed = &gasUsed
		}
	}

	// Parse optional maxGasUsed
	if maxGasUsedStr, ok := args["maxGasUsed"].(string); ok && maxGasUsedStr != "" {
		if gasUsed, ok := argUintLenient(maxGasUsedStr); ok {
			filter.MaxGasUsed = &gasUsed
		}
	}

	// Parse optional direction (overrides txType if both specified)
	if direction, ok := args["direction"].(string); ok {
		switch direction {
		case "SENT":
			filter.TxType = port.TxTypeSent
		case "RECEIVED":
			filter.TxType = port.TxTypeReceived
		case "ALL":
			filter.TxType = port.TxTypeAll
		}
	}

	return filter, nil
}

// resolveGasStats resolves gas usage statistics for a block range
func (s *Schema) resolveGasStats(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Parse fromBlock
	fromBlockStr, err := argRequired[string](p.Args, "fromBlock", "invalid fromBlock")
	if err != nil {
		return nil, err
	}
	fromBlock, err := argUint("fromBlock", fromBlockStr, "invalid fromBlock format")
	if err != nil {
		return nil, err
	}

	// Parse toBlock
	toBlockStr, err := argRequired[string](p.Args, "toBlock", "invalid toBlock")
	if err != nil {
		return nil, err
	}
	toBlock, err := argUint("toBlock", toBlockStr, "invalid toBlock format")
	if err != nil {
		return nil, err
	}

	histStorage := s.storage

	stats, err := histStorage.GetGasStatsByBlockRange(ctx, fromBlock, toBlock)
	if err != nil {
		return nil, s.resolveFailure("failed to get gas stats", err, zap.Uint64("fromBlock", fromBlock), zap.Uint64("toBlock", toBlock))
	}

	return map[string]interface{}{
		"totalGasUsed":     fmt.Sprintf("%d", stats.TotalGasUsed),
		"totalGasLimit":    fmt.Sprintf("%d", stats.TotalGasLimit),
		"averageGasUsed":   fmt.Sprintf("%d", stats.AverageGasUsed),
		"averageGasPrice":  stats.AverageGasPrice.String(),
		"blockCount":       fmt.Sprintf("%d", stats.BlockCount),
		"transactionCount": fmt.Sprintf("%d", stats.TransactionCount),
	}, nil
}

// resolveAddressGasStats resolves gas usage statistics for a specific address
func (s *Schema) resolveAddressGasStats(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Parse address
	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}
	address := argAddressLenient(addressStr)

	// Parse fromBlock
	fromBlockStr, err := argRequired[string](p.Args, "fromBlock", "invalid fromBlock")
	if err != nil {
		return nil, err
	}
	fromBlock, err := argUint("fromBlock", fromBlockStr, "invalid fromBlock format")
	if err != nil {
		return nil, err
	}

	// Parse toBlock
	toBlockStr, err := argRequired[string](p.Args, "toBlock", "invalid toBlock")
	if err != nil {
		return nil, err
	}
	toBlock, err := argUint("toBlock", toBlockStr, "invalid toBlock format")
	if err != nil {
		return nil, err
	}

	histStorage := s.storage

	stats, err := histStorage.GetGasStatsByAddress(ctx, address, fromBlock, toBlock)
	if err != nil {
		return nil, s.resolveFailure("failed to get address gas stats", err, zap.String("address", address.Hex()), zap.Uint64("fromBlock", fromBlock), zap.Uint64("toBlock", toBlock))
	}

	return map[string]interface{}{
		"address":          stats.Address.Hex(),
		"totalGasUsed":     fmt.Sprintf("%d", stats.TotalGasUsed),
		"transactionCount": fmt.Sprintf("%d", stats.TransactionCount),
		"averageGasPerTx":  fmt.Sprintf("%d", stats.AverageGasPerTx),
		"totalFeesPaid":    stats.TotalFeesPaid.String(),
	}, nil
}

// resolveTopAddressesByGasUsed resolves top addresses by total gas used
func (s *Schema) resolveTopAddressesByGasUsed(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Parse limit
	limit := constants.DefaultPaginationLimit
	if l, ok := p.Args["limit"].(int); ok && l > 0 {
		limit = l
		if limit > 100 {
			limit = 100
		}
	}

	// Parse fromBlock
	fromBlockStr, err := argRequired[string](p.Args, "fromBlock", "invalid fromBlock")
	if err != nil {
		return nil, err
	}
	fromBlock, err := argUint("fromBlock", fromBlockStr, "invalid fromBlock format")
	if err != nil {
		return nil, err
	}

	// Parse toBlock
	toBlockStr, err := argRequired[string](p.Args, "toBlock", "invalid toBlock")
	if err != nil {
		return nil, err
	}
	toBlock, err := argUint("toBlock", toBlockStr, "invalid toBlock format")
	if err != nil {
		return nil, err
	}

	histStorage := s.storage

	statsList, err := histStorage.GetTopAddressesByGasUsed(ctx, limit, fromBlock, toBlock)
	if err != nil {
		return nil, s.resolveFailure("failed to get top addresses by gas used", err, zap.Int("limit", limit), zap.Uint64("fromBlock", fromBlock), zap.Uint64("toBlock", toBlock))
	}

	// Convert to response format
	result := make([]map[string]interface{}, len(statsList))
	for i, stats := range statsList {
		result[i] = map[string]interface{}{
			"address":          stats.Address.Hex(),
			"totalGasUsed":     fmt.Sprintf("%d", stats.TotalGasUsed),
			"transactionCount": fmt.Sprintf("%d", stats.TransactionCount),
			"averageGasPerTx":  fmt.Sprintf("%d", stats.AverageGasPerTx),
			"totalFeesPaid":    stats.TotalFeesPaid.String(),
		}
	}

	return result, nil
}

// resolveTopAddressesByTxCount resolves top addresses by transaction count
func (s *Schema) resolveTopAddressesByTxCount(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Parse limit
	limit := constants.DefaultPaginationLimit
	if l, ok := p.Args["limit"].(int); ok && l > 0 {
		limit = l
		if limit > 100 {
			limit = 100
		}
	}

	// Parse fromBlock
	fromBlockStr, err := argRequired[string](p.Args, "fromBlock", "invalid fromBlock")
	if err != nil {
		return nil, err
	}
	fromBlock, err := argUint("fromBlock", fromBlockStr, "invalid fromBlock format")
	if err != nil {
		return nil, err
	}

	// Parse toBlock
	toBlockStr, err := argRequired[string](p.Args, "toBlock", "invalid toBlock")
	if err != nil {
		return nil, err
	}
	toBlock, err := argUint("toBlock", toBlockStr, "invalid toBlock format")
	if err != nil {
		return nil, err
	}

	histStorage := s.storage

	statsList, err := histStorage.GetTopAddressesByTxCount(ctx, limit, fromBlock, toBlock)
	if err != nil {
		return nil, s.resolveFailure("failed to get top addresses by tx count", err, zap.Int("limit", limit), zap.Uint64("fromBlock", fromBlock), zap.Uint64("toBlock", toBlock))
	}

	// Convert to response format
	result := make([]map[string]interface{}, len(statsList))
	for i, stats := range statsList {
		result[i] = map[string]interface{}{
			"address":            stats.Address.Hex(),
			"transactionCount":   fmt.Sprintf("%d", stats.TransactionCount),
			"totalGasUsed":       fmt.Sprintf("%d", stats.TotalGasUsed),
			"lastActivityBlock":  fmt.Sprintf("%d", stats.LastActivityBlock),
			"firstActivityBlock": fmt.Sprintf("%d", stats.FirstActivityBlock),
		}
	}

	return result, nil
}

// resolveNetworkMetrics resolves network activity metrics for a time range
func (s *Schema) resolveNetworkMetrics(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Parse fromTime
	fromTimeStr, err := argRequired[string](p.Args, "fromTime", "invalid fromTime")
	if err != nil {
		return nil, err
	}
	fromTime, err := argUint("fromTime", fromTimeStr, "invalid fromTime format")
	if err != nil {
		return nil, err
	}

	// Parse toTime
	toTimeStr, err := argRequired[string](p.Args, "toTime", "invalid toTime")
	if err != nil {
		return nil, err
	}
	toTime, err := argUint("toTime", toTimeStr, "invalid toTime format")
	if err != nil {
		return nil, err
	}

	histStorage := s.storage

	metrics, err := histStorage.GetNetworkMetrics(ctx, fromTime, toTime)
	if err != nil {
		return nil, s.resolveFailure("failed to get network metrics", err, zap.Uint64("fromTime", fromTime), zap.Uint64("toTime", toTime))
	}

	return map[string]interface{}{
		"tps":               metrics.TPS,
		"blockTime":         metrics.BlockTime,
		"totalBlocks":       fmt.Sprintf("%d", metrics.TotalBlocks),
		"totalTransactions": fmt.Sprintf("%d", metrics.TotalTransactions),
		"averageBlockSize":  fmt.Sprintf("%d", metrics.AverageBlockSize),
		"timePeriod":        fmt.Sprintf("%d", metrics.TimePeriod),
	}, nil
}

// resolveAddressStats resolves aggregated statistics for an address
func (s *Schema) resolveAddressStats(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}
	address := argAddressLenient(addressStr)

	histStorage := s.storage

	stats, err := histStorage.GetAddressStats(ctx, address)
	if err != nil {
		return nil, s.resolveFailure("failed to get address stats", err, zap.String("address", addressStr))
	}

	result := map[string]interface{}{
		"address":                  stats.Address.Hex(),
		"totalTransactions":        int(stats.TotalTransactions),
		"sentCount":                int(stats.SentCount),
		"receivedCount":            int(stats.ReceivedCount),
		"successCount":             int(stats.SuccessCount),
		"failedCount":              int(stats.FailedCount),
		"totalGasUsed":             fmt.Sprintf("%d", stats.TotalGasUsed),
		"totalGasCost":             stats.TotalGasCost.String(),
		"totalValueSent":           stats.TotalValueSent.String(),
		"totalValueReceived":       stats.TotalValueReceived.String(),
		"contractInteractionCount": int(stats.ContractInteractionCount),
		"uniqueAddressCount":       int(stats.UniqueAddressCount),
	}

	if stats.FirstTransactionTimestamp > 0 {
		result["firstTransactionTimestamp"] = fmt.Sprintf("%d", stats.FirstTransactionTimestamp)
	}
	if stats.LastTransactionTimestamp > 0 {
		result["lastTransactionTimestamp"] = fmt.Sprintf("%d", stats.LastTransactionTimestamp)
	}

	return result, nil
}
