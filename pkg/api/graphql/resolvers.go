package graphql

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// resolveStreamSequence resolves the sequence of the last committed change
// stream event (refactoring plan R3-4).
func (s *Schema) resolveStreamSequence(p graphql.ResolveParams) (interface{}, error) {
	if s.stream == nil {
		return nil, nil
	}
	seq, err := s.stream.LastOutboxSeq(p.Context)
	if err != nil {
		return nil, err
	}
	return fmt.Sprintf("%d", seq), nil
}

// resolveLatestHeight resolves the latest indexed block height
func (s *Schema) resolveLatestHeight(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	height, err := s.storage.GetLatestHeight(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return "0", nil
		}
		return nil, s.resolveFailure("failed to get latest height", err)
	}

	return fmt.Sprintf("%d", height), nil
}

// resolveBlock resolves a block by number
func (s *Schema) resolveBlock(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	numberStr, err := argRequired[string](p.Args, "number", "invalid block number")
	if err != nil {
		return nil, err
	}

	number, err := argUint("number", numberStr, "invalid block number format")
	if err != nil {
		return nil, err
	}

	block, err := s.storage.GetBlock(ctx, number)
	if err != nil {
		return nil, s.resolveFailure("failed to get block", err, zap.Uint64("number", number))
	}

	return s.blockToMap(block), nil
}

// resolveBlockByHash resolves a block by hash
func (s *Schema) resolveBlockByHash(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	hashStr, err := argRequired[string](p.Args, "hash", "invalid block hash")
	if err != nil {
		return nil, err
	}

	hash := argHashLenient(hashStr)
	block, err := s.storage.GetBlockByHash(ctx, hash)
	if err != nil {
		return nil, s.resolveFailure("failed to get block by hash", err, zap.String("hash", hashStr))
	}

	return s.blockToMap(block), nil
}

// resolveBlocks resolves blocks with filtering and pagination
func (s *Schema) resolveBlocks(p graphql.ResolveParams) (interface{}, error) {
	ctx := extractContext(p.Context)
	pagination := parsePaginationParams(p, 0)
	filter := parseBlockFilter(p)
	userRequestedRange := filter.hasNumberFilter()
	var after *uint64
	if pagination.After != "" {
		n, err := parseBlockCursor(pagination.After)
		if err != nil {
			return nil, err
		}
		after = &n
		pagination.Offset = 0 // a cursor replaces the offset, as in port.Page
	}

	// Stores with a snapshot window can read the indexed tip and default
	// height range together. Explicit ranges retain the generic reader path.
	var latestHeight uint64
	var blocks []*model.Block
	var err error
	reader, windowRead := s.storage.(port.LatestBlockWindowReader)
	windowRead = windowRead && !userRequestedRange && after == nil
	if windowRead {
		latestHeight, blocks, err = reader.GetLatestBlockWindow(ctx, pagination.Offset, pagination.Limit)
	} else {
		latestHeight, err = s.storage.GetLatestHeight(ctx)
	}
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return emptyConnection(false), nil
		}
		return nil, fmt.Errorf("failed to get latest height: %w", s.resolveFailure("failed to get latest height", err))
	}

	// Set default range if not specified
	if !userRequestedRange {
		filter.NumberTo = latestHeight
	} else if filter.NumberTo == 0 {
		filter.NumberTo = latestHeight
	}

	// Validate range
	if filter.NumberFrom > filter.NumberTo {
		return nil, refuseArgument("filter.numberFrom", "invalid block range: numberFrom (%d) > numberTo (%d)", filter.NumberFrom, filter.NumberTo)
	}

	// Calculate block range based on pagination mode
	// Default queries (no user filter) use reverse order (latest blocks first)
	// User-filtered queries use forward order
	var blockRange BlockRange
	var ok bool
	if after != nil {
		if blockRange, ok, err = blockRangeAfter(*after, filter, latestHeight, pagination.Limit, userRequestedRange); err != nil {
			return nil, err
		}
	} else {
		blockRange, ok = s.calculateBlockRange(filter, latestHeight, pagination, userRequestedRange)
	}
	if !ok {
		return emptyConnection(after != nil || pagination.Offset > 0), nil
	}

	// Fetch and filter blocks
	if !windowRead {
		blocks, err = s.storage.GetBlocks(ctx, blockRange.StartBlock, blockRange.EndBlock)
		if err != nil {
			return nil, fmt.Errorf("failed to get blocks: %w", s.resolveFailure("failed to get blocks", err, zap.Uint64("startBlock", blockRange.StartBlock), zap.Uint64("endBlock", blockRange.EndBlock)))
		}
	}

	filteredBlocks := filterBlocks(blocks, filter)
	nodes := s.blocksToNodes(filteredBlocks)
	result := s.buildBlockConnectionResponse(filteredBlocks, nodes, filter, blockRange, pagination, latestHeight, !userRequestedRange)
	// graphql-go resolves this function only if totalCount is selected,
	// including aliases/fragments. Memoize for repeated aliases in a query.
	result["totalCount"] = sync.OnceValue(func() interface{} {
		return s.calculateBlockTotalCount(ctx, filter, filteredBlocks, latestHeight)
	})
	return result, nil
}

// calculateBlockRange calculates the block range for pagination
// userRequestedRange indicates whether the user explicitly specified a number range filter
func (s *Schema) calculateBlockRange(filter BlockFilter, latestHeight uint64, pagination PaginationParams, userRequestedRange bool) (BlockRange, bool) {
	if !userRequestedRange {
		return calculateBlockRangeReverse(latestHeight, pagination.Offset, pagination.Limit)
	}
	return calculateBlockRangeForward(filter.NumberFrom, filter.NumberTo, pagination.Offset, pagination.Limit)
}

// blocksToNodes converts blocks to GraphQL nodes
func (s *Schema) blocksToNodes(blocks []*model.Block) []interface{} {
	nodes := make([]interface{}, len(blocks))
	for i, block := range blocks {
		nodes[i] = s.blockToMap(block)
	}
	return nodes
}

// calculateBlockTotalCount calculates total count based on filters
func (s *Schema) calculateBlockTotalCount(ctx context.Context, filter BlockFilter, filteredBlocks []*model.Block, latestHeight uint64) int {
	if filter.hasTimestampFilter() || filter.hasMinerFilter() {
		return len(filteredBlocks)
	}

	if count, err := s.storage.GetBlockCount(ctx); err == nil {
		return int(count)
	}
	return int(latestHeight + 1)
}

// buildBlockConnectionResponse builds the GraphQL connection response for
// blocks. newestFirst is the list without a number filter, whose pages go down
// the chain and are ascending inside.
//
// endCursor is the block of the page the list continues behind: the lowest of
// a newest-first page, the highest of a range page. A filtered page with no
// match while more follows names the last block it read instead.
func (s *Schema) buildBlockConnectionResponse(blocks []*model.Block, nodes []interface{}, filter BlockFilter, blockRange BlockRange, pagination PaginationParams, latestHeight uint64, newestFirst bool) map[string]interface{} {
	hasNextPage := blockRange.StartBlock > 0
	edge := blockRange.StartBlock
	if !newestFirst {
		// Blocks not indexed yet are not another page.
		hasNextPage = blockRange.EndBlock < min(filter.NumberTo, latestHeight)
		edge = blockRange.EndBlock
	}

	var startCursor, endCursor interface{}
	switch {
	case len(blocks) > 0:
		first, last := blocks[0].Number, blocks[len(blocks)-1].Number
		if newestFirst {
			first, last = last, first
		}
		startCursor = fmt.Sprintf("%d", first)
		endCursor = fmt.Sprintf("%d", last)
	case hasNextPage:
		endCursor = fmt.Sprintf("%d", edge)
	}

	return buildConnectionResponse(ConnectionResponse{
		Nodes:           nodes,
		HasNextPage:     hasNextPage,
		HasPreviousPage: pagination.After != "" || pagination.Offset > 0,
		StartCursor:     startCursor,
		EndCursor:       endCursor,
	})
}

// resolveBlocksRange resolves blocks in a specific range (optimized for frontend catch-up)
// Returns blocks from startNumber to endNumber (inclusive) with a maximum of 100 blocks
func (s *Schema) resolveBlocksRange(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Parse start and end block numbers
	startNumberStr, err := argRequired[string](p.Args, "startNumber", "invalid startNumber")
	if err != nil {
		return nil, err
	}
	endNumberStr, err := argRequired[string](p.Args, "endNumber", "invalid endNumber")
	if err != nil {
		return nil, err
	}

	startNumber, err := argUint("startNumber", startNumberStr, "invalid startNumber format")
	if err != nil {
		return nil, err
	}
	endNumber, err := argUint("endNumber", endNumberStr, "invalid endNumber format")
	if err != nil {
		return nil, err
	}

	// Validate range
	if startNumber > endNumber {
		return nil, refuseArgument("startNumber", "startNumber (%d) cannot be greater than endNumber (%d)", startNumber, endNumber)
	}

	// Limit range to 100 blocks for performance
	const maxRange = 100
	// Compare the distance: the size of the widest range does not fit uint64.
	if endNumber-startNumber >= maxRange {
		endNumber = startNumber + maxRange - 1
		s.logger.Warn("blocksRange request limited to 100 blocks",
			zap.Uint64("requestedStart", startNumber),
			zap.Uint64("adjustedEnd", endNumber))
	}

	// Get latest height for sync status
	latestHeight, err := s.storage.GetLatestHeight(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get latest height: %w", s.resolveFailure("failed to get latest height", err))
	}

	// Adjust endNumber if it exceeds latest height
	if endNumber > latestHeight {
		endNumber = latestHeight
	}

	// Check if there are no blocks to return
	if startNumber > latestHeight {
		return map[string]interface{}{
			"blocks":       []interface{}{},
			"startNumber":  fmt.Sprintf("%d", startNumber),
			"endNumber":    fmt.Sprintf("%d", startNumber),
			"count":        0,
			"hasMore":      false,
			"latestHeight": fmt.Sprintf("%d", latestHeight),
		}, nil
	}

	// Parse optional flags. includeReceipts changes nothing: Transaction.receipt
	// is read when it is selected.
	includeTransactions := true // default to include
	if it, ok := p.Args["includeTransactions"].(bool); ok {
		includeTransactions = it
	}
	// Fetch blocks in range
	blocks := make([]interface{}, 0, endNumber-startNumber+1)
	scan := blockScan{from: startNumber, to: endNumber, first: blockReadChunk}
	err = scanBlocks(ctx, s.storage, scan, func(height uint64, block *model.Block, err error) (bool, error) {
		if err != nil {
			s.logger.Warn("failed to get block in range",
				zap.Uint64("blockNumber", height),
				zap.Error(err))
			return true, nil // Skip missing blocks
		}

		blockMap := s.blockToMap(block)

		// Optionally exclude transactions for lighter response
		if !includeTransactions {
			blockMap["transactions"] = []interface{}{}
		}

		blocks = append(blocks, blockMap)
		return true, nil
	})
	if err != nil {
		return nil, err
	}

	// Determine if there are more blocks available
	hasMore := endNumber < latestHeight

	return map[string]interface{}{
		"blocks":       blocks,
		"startNumber":  fmt.Sprintf("%d", startNumber),
		"endNumber":    fmt.Sprintf("%d", endNumber),
		"count":        len(blocks),
		"hasMore":      hasMore,
		"latestHeight": fmt.Sprintf("%d", latestHeight),
	}, nil
}

// resolveTransaction resolves a transaction by hash
func (s *Schema) resolveTransaction(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	hashStr, err := argRequired[string](p.Args, "hash", "invalid transaction hash")
	if err != nil {
		return nil, err
	}

	hash := argHashLenient(hashStr)
	tx, location, err := s.storage.GetTransaction(ctx, hash)
	if err != nil {
		return nil, s.resolveFailure("failed to get transaction", err, zap.String("hash", hashStr))
	}

	result := s.transactionToMap(tx, location)
	if location != nil {
		if block, err := s.storage.GetBlock(ctx, location.BlockHeight); err == nil && block != nil {
			result["blockTimestamp"] = fmt.Sprintf("%d", block.Time)
		}
	}

	return result, nil
}

// resolveTransactions resolves transactions with filtering and pagination
func (s *Schema) resolveTransactions(p graphql.ResolveParams) (interface{}, error) {
	ctx := extractContext(p.Context)
	pagination := parsePaginationParams(p, 0)
	filter := parseTransactionFilter(p)
	var cursorHash common.Hash
	if pagination.After != "" {
		var err error
		if cursorHash, err = parseTxCursor(pagination.After); err != nil {
			return nil, err
		}
		pagination.Offset = 0 // a cursor replaces the offset, as in port.Page
	}

	// Get latest height
	latestHeight, err := s.storage.GetLatestHeight(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return emptyConnection(false), nil
		}
		return nil, fmt.Errorf("failed to get latest height: %w", s.resolveFailure("failed to get latest height", err))
	}

	var after *txCursor
	if pagination.After != "" {
		if after, err = s.txCursorAt(ctx, cursorHash, filter, latestHeight); err != nil {
			return nil, err
		}
	}

	// Without a block range, read only as many recent blocks as the page
	// needs instead of loading the whole chain.
	if filter.BlockNumberFrom == 0 && filter.BlockNumberTo == 0 {
		return s.recentTransactions(ctx, filter, pagination, after, latestHeight)
	}

	// Set default and validate block range
	blockFrom, blockTo, cut := s.normalizeBlockRange(filter.BlockNumberFrom, filter.BlockNumberTo, latestHeight, true)
	if blockFrom > blockTo {
		return nil, refuseArgument("filter.blockNumberFrom", "invalid block range: blockNumberFrom (%d) > blockNumberTo (%d)", blockFrom, blockTo)
	}
	if after != nil {
		return s.rangeTransactionsAfter(ctx, filter, pagination, after, blockFrom, blockTo, cut)
	}

	// Read the blocks a chunk at a time and keep only the matches, so a long
	// range does not hold every block of it in memory.
	var filteredTxs []map[string]interface{}
	plan := s.transactionScans(ctx, filter, blockFrom, blockTo)
	for _, scan := range plan.scans {
		err = scanBlocks(ctx, s.storage, scan, func(h uint64, block *model.Block, err error) (bool, error) {
			if errors.Is(err, port.ErrNotFound) || (err != nil && plan.skips(h)) {
				return true, nil
			}
			if err != nil {
				return false, fmt.Errorf("failed to get block %d: %w", h, s.resolveFailure("failed to get block", err, zap.Uint64("blockNumber", h)))
			}
			filteredTxs = append(filteredTxs, s.filterTransactionsFromBlocks([]*model.Block{block}, filter)...)
			return true, nil
		})
		if err != nil {
			return nil, err
		}
	}
	reverseSlice(filteredTxs) // DESC order (newest first)

	totalCount := s.calculateTxTotalCount(ctx, filter, filteredTxs)
	paginatedTxs := applyPagination(filteredTxs, pagination.Offset, pagination.Limit)

	resp := s.buildTxConnectionResponse(paginatedTxs, totalCount, len(filteredTxs), pagination)
	if cut != nil {
		markScanStopped(resp, *cut)
	}
	return resp, nil
}

// maxRange is the most blocks a query with a block range reads, plus one.
const maxRange = uint64(10000)

// normalizeBlockRange fills an open end of a block range with the latest
// height and cuts a range longer than maxRange to the part read first:
// the newest blocks for a list served newest first, the oldest otherwise.
// cut is the last block read when the range was cut (the lowest for
// newestFirst, the highest otherwise), nil when it was not.
func (s *Schema) normalizeBlockRange(from, to, latestHeight uint64, newestFirst bool) (uint64, uint64, *uint64) {
	if to == 0 {
		to = latestHeight
	}
	if from > to || to-from <= maxRange {
		return from, to, nil
	}
	if newestFirst {
		from = to - maxRange
		return from, to, &from
	}
	to = from + maxRange
	return from, to, &to
}

// filterTransactionsFromBlocks filters transactions from blocks based on filter criteria
func (s *Schema) filterTransactionsFromBlocks(blocks []*model.Block, filter TransactionFilter) []map[string]interface{} {
	var filteredTxs []map[string]interface{}

	for _, block := range blocks {
		if block == nil {
			continue
		}

		for i, tx := range block.Transactions {
			if !s.matchesTransactionFilter(tx, filter) {
				continue
			}

			location := &port.TxLocation{
				BlockHeight: block.Number,
				BlockHash:   block.Hash,
				TxIndex:     uint64(i),
			}
			txMap := s.transactionToMap(tx, location)
			txMap["blockTimestamp"] = fmt.Sprintf("%d", block.Time)
			filteredTxs = append(filteredTxs, txMap)
		}
	}

	return filteredTxs
}

// matchesTransactionFilter checks if a transaction matches the filter criteria
func (s *Schema) matchesTransactionFilter(tx *model.Transaction, filter TransactionFilter) bool {
	if filter.TxType != nil && int(tx.Type) != *filter.TxType {
		return false
	}
	if filter.From != nil && tx.From != *filter.From {
		return false
	}
	if filter.To != nil {
		if tx.To == nil || *tx.To != *filter.To {
			return false
		}
	}
	return true
}

// calculateTxTotalCount calculates total transaction count based on filters
func (s *Schema) calculateTxTotalCount(ctx context.Context, filter TransactionFilter, filteredTxs []map[string]interface{}) int {
	if filter.hasAddressFilter() {
		return len(filteredTxs)
	}

	if count, err := s.storage.GetTransactionCount(ctx); err == nil {
		return int(count)
	}
	return len(filteredTxs)
}

// buildTxConnectionResponse builds the GraphQL connection response for transactions
func (s *Schema) buildTxConnectionResponse(txs []map[string]interface{}, totalCount, totalFiltered int, pagination PaginationParams) map[string]interface{} {
	end := pagination.Offset + pagination.Limit
	if end > totalFiltered {
		end = totalFiltered
	}

	var startCursor, endCursor interface{}
	if len(txs) > 0 {
		if hash, ok := txs[0]["hash"].(string); ok {
			startCursor = hash
		}
		if hash, ok := txs[len(txs)-1]["hash"].(string); ok {
			endCursor = hash
		}
	}

	return buildConnectionResponse(ConnectionResponse{
		Nodes:           toInterfaceSlice(txs),
		TotalCount:      totalCount,
		HasNextPage:     end < totalFiltered,
		HasPreviousPage: pagination.After != "" || pagination.Offset > 0,
		StartCursor:     startCursor,
		EndCursor:       endCursor,
	})
}

// toInterfaceSlice converts []map[string]interface{} to []interface{}
func toInterfaceSlice(maps []map[string]interface{}) []interface{} {
	result := make([]interface{}, len(maps))
	for i, m := range maps {
		result[i] = m
	}
	return result
}

// resolveTransactionsByAddress resolves transactions by address
func (s *Schema) resolveTransactionsByAddress(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Fetch transaction hashes from storage
	txHashes, next, err := s.storage.GetTransactionsByAddress(ctx, address, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, fmt.Errorf("failed to get transactions by address: %w", s.resolveFailure("failed to get transactions by address", err, zap.String("address", addressStr)))
	}

	// Convert transaction results to full transaction objects
	txs, locations := s.addressTransactions(ctx, txHashes, addressStr)
	blockTimestamps := s.blockTimestamps(ctx, locations)
	nodes := make([]interface{}, 0, len(txHashes))
	for i, tx := range txs {
		if tx == nil {
			continue
		}
		txMap := s.transactionToMap(tx, locations[i])
		setBlockTimestamp(txMap, locations[i], blockTimestamps)
		nodes = append(nodes, txMap)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveReceipt resolves a receipt by transaction hash. Stored receipts
// are complete (storage schema v2), so they are returned as stored.
func (s *Schema) resolveReceipt(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	hashStr, err := argRequired[string](p.Args, "transactionHash", "invalid transaction hash")
	if err != nil {
		return nil, err
	}

	hash := argHashLenient(hashStr)
	receipt, err := s.storage.GetReceipt(ctx, hash)
	if err != nil {
		return nil, s.resolveFailure("failed to get receipt", err, zap.String("hash", hashStr))
	}

	return s.receiptToMap(gethconv.ReceiptToGeth(receipt)), nil
}

// resolveReceiptsByBlock resolves receipts by block number
func (s *Schema) resolveReceiptsByBlock(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	numberStr, err := argRequired[string](p.Args, "blockNumber", "invalid block number")
	if err != nil {
		return nil, err
	}

	number, err := argUint("blockNumber", numberStr, "invalid block number format")
	if err != nil {
		return nil, err
	}

	receipts, err := s.storage.GetReceiptsByBlockNumber(ctx, number)
	if err != nil {
		return nil, s.resolveFailure("failed to get receipts by block", err, zap.Uint64("number", number))
	}

	result := make([]interface{}, len(receipts))
	for i, receipt := range receipts {
		result[i] = s.receiptToMap(gethconv.ReceiptToGeth(receipt))
	}

	return result, nil
}

// resolveLogs resolves logs with filtering and pagination
func (s *Schema) resolveLogs(p graphql.ResolveParams) (interface{}, error) {
	ctx := extractContext(p.Context)
	decode := s.getDecodeParam(p)
	pagination := parsePaginationParams(p, 100)

	filter, err := parseLogFilter(p)
	if err != nil {
		return nil, err
	}
	var after *logCursor
	if pagination.After != "" {
		if after, err = parseLogCursor(pagination.After); err != nil {
			return nil, err
		}
		pagination.Offset = 0 // a cursor replaces the offset, as in port.Page
	}

	// Get latest height
	latestHeight, err := s.storage.GetLatestHeight(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return emptyConnection(false), nil
		}
		return nil, fmt.Errorf("failed to get latest height: %w", s.resolveFailure("failed to get latest height", err))
	}

	// Without a block range, read only as many blocks as the page needs.
	if filter.BlockNumberFrom == 0 && filter.BlockNumberTo == 0 {
		return s.earliestLogs(ctx, filter, pagination, after, latestHeight, decode)
	}

	// Set default and validate block range
	blockFrom, blockTo, cut := s.normalizeBlockRange(filter.BlockNumberFrom, filter.BlockNumberTo, latestHeight, false)
	if blockFrom > blockTo {
		return nil, refuseArgument("filter.blockNumberFrom", "invalid block range: blockNumberFrom (%d) > blockNumberTo (%d)", blockFrom, blockTo)
	}

	// Collect and filter logs
	filteredLogs, err := s.collectLogsFromBlockRange(ctx, blockFrom, blockTo, filter, decode)
	if err != nil {
		return nil, err
	}

	totalCount := len(filteredLogs)
	if after != nil {
		if filteredLogs, err = after.rest(filteredLogs); err != nil {
			return nil, err
		}
	}
	resp := s.buildLogConnectionResponse(filteredLogs, totalCount, pagination)
	if cut != nil {
		markScanStopped(resp, *cut)
	}
	return resp, nil
}

// getDecodeParam extracts the decode parameter from GraphQL args
func (s *Schema) getDecodeParam(p graphql.ResolveParams) bool {
	if d, ok := p.Args["decode"].(bool); ok {
		return d
	}
	return false
}

// collectLogsFromBlockRange collects logs from receipts in the block range
func (s *Schema) collectLogsFromBlockRange(ctx context.Context, blockFrom, blockTo uint64, filter LogFilter, decode bool) ([]map[string]interface{}, error) {
	var filteredLogs []map[string]interface{}

	// last ends the loop at blockTo, which may be the largest height.
	for blockNum, last := blockFrom, false; !last && blockNum <= blockTo; blockNum++ {
		last = blockNum == blockTo
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		receipts, err := s.storage.GetReceiptsByBlockNumber(ctx, blockNum)
		if err != nil {
			if !errors.Is(err, port.ErrNotFound) {
				s.logger.Error("failed to get receipts for block",
					zap.Uint64("blockNumber", blockNum),
					zap.Error(err))
			}
			continue
		}

		for _, receipt := range receipts {
			if receipt == nil {
				continue
			}

			for _, log := range receipt.Logs {
				if filter.matchesLog(log) {
					filteredLogs = append(filteredLogs, s.logToMapWithDecode(log, decode))
				}
			}
		}
	}

	return filteredLogs, nil
}

// buildLogConnectionResponse builds the GraphQL connection response of the
// page pagination asks of matches: all the matches read, or with a cursor
// those after it.
func (s *Schema) buildLogConnectionResponse(matches []map[string]interface{}, totalCount int, pagination PaginationParams) map[string]interface{} {
	logs := applyPagination(matches, pagination.Offset, pagination.Limit)

	var startCursor, endCursor interface{}
	if len(logs) > 0 {
		startCursor = s.buildLogCursor(logs[0])
		endCursor = s.buildLogCursor(logs[len(logs)-1])
	}

	return buildConnectionResponse(ConnectionResponse{
		Nodes:           toInterfaceSlice(logs),
		TotalCount:      totalCount,
		HasNextPage:     pagination.Offset+pagination.Limit < len(matches),
		HasPreviousPage: pagination.After != "" || pagination.Offset > 0,
		StartCursor:     startCursor,
		EndCursor:       endCursor,
	})
}

// buildLogCursor builds a cursor string for a log entry
func (s *Schema) buildLogCursor(log map[string]interface{}) interface{} {
	if txHash, ok := log["transactionHash"].(string); ok {
		if logIndex, ok := log["logIndex"].(int); ok {
			return fmt.Sprintf("%s:%d", txHash, logIndex)
		}
	}
	return nil
}

// models reads blocks and transactions as the chain-neutral model, so hashes,
// transaction types and senders are the ones the chain reports.
