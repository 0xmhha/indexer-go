package storage

import (
	"context"
	"fmt"
	"sort"

	"github.com/cockroachdb/pebble"
	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// ========== Log Reader Methods ==========

// GetLogs returns logs matching the given filter
func (s *PebbleStorage) GetLogs(ctx context.Context, filter *port.LogFilter) ([]*model.Log, error) {
	if err := s.ensureNotClosed(); err != nil {
		return nil, err
	}

	if filter == nil {
		return nil, fmt.Errorf("filter cannot be nil")
	}

	// Validate block range
	if filter.ToBlock > 0 && filter.FromBlock > filter.ToBlock {
		return nil, fmt.Errorf("fromBlock (%d) cannot be greater than toBlock (%d)", filter.FromBlock, filter.ToBlock)
	}

	// If toBlock is 0, use latest height
	toBlock := filter.ToBlock
	if toBlock == 0 {
		latestHeight, err := s.GetLatestHeight(ctx)
		if err != nil && err != port.ErrNotFound {
			return nil, fmt.Errorf("failed to get latest height: %w", err)
		}
		toBlock = latestHeight
		if filter.FromBlock > toBlock {
			// Nothing is indexed at or above FromBlock yet.
			return []*model.Log{}, nil
		}
	}

	// Enforce maximum block range to prevent memory exhaustion
	const maxBlockRange = 10000
	if toBlock-filter.FromBlock > maxBlockRange {
		return nil, fmt.Errorf("block range too large: %d blocks (max %d)", toBlock-filter.FromBlock, maxBlockRange)
	}

	logs := make([]*model.Log, 0, 64)

	// Strategy 1: If specific addresses are provided, use address index
	// Repeated options are skipped so that each log is returned once; logs
	// from several options are sorted into chain order below.
	sortLogs := false
	if len(filter.Addresses) > 0 {
		seen := make(map[common.Address]bool, len(filter.Addresses))
		for _, addr := range filter.Addresses {
			if seen[addr] {
				continue
			}
			seen[addr] = true
			addrLogs, err := s.getLogsByAddressRange(ctx, addr, filter.FromBlock, toBlock)
			if err != nil {
				return nil, err
			}
			logs = append(logs, addrLogs...)
		}
		sortLogs = len(seen) > 1
	} else if len(filter.Topics) > 0 && len(filter.Topics[0]) > 0 {
		// Strategy 2: If topic0 is specified, use topic0 index
		seen := make(map[common.Hash]bool, len(filter.Topics[0]))
		for _, topic := range filter.Topics[0] {
			if seen[topic] {
				continue
			}
			seen[topic] = true
			topicLogs, err := s.getLogsByTopicRange(ctx, topic, 0, filter.FromBlock, toBlock)
			if err != nil {
				return nil, err
			}
			logs = append(logs, topicLogs...)
		}
		sortLogs = len(seen) > 1
	} else {
		// Strategy 3: Scan all logs in block range
		// last ends the loop at toBlock, which may be the largest height.
		for blockNum, last := filter.FromBlock, false; !last && blockNum <= toBlock; blockNum++ {
			last = blockNum == toBlock
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			blockLogs, err := s.GetLogsByBlock(ctx, blockNum)
			if err != nil && err != port.ErrNotFound {
				return nil, err
			}
			logs = append(logs, blockLogs...)
		}
	}

	if sortLogs {
		sortLogsInChainOrder(logs)
	}

	// Apply topic filters
	logs = s.filterLogsByTopics(logs, filter.Topics)

	// Apply address filter if we scanned by topics or block range
	if len(filter.Addresses) == 0 && (len(filter.Topics) > 0 || len(logs) > 0) {
		logs = s.filterLogsByAddresses(logs, filter.Addresses)
	}

	return logs, nil
}

// GetLogsByBlock returns all logs in a specific block
func (s *PebbleStorage) GetLogsByBlock(ctx context.Context, blockNumber uint64) ([]*model.Log, error) {
	if err := s.ensureNotClosed(); err != nil {
		return nil, err
	}

	prefix := LogBlockIndexKeyPrefix(blockNumber)
	upperBound := make([]byte, len(prefix), len(prefix)+1)
	copy(upperBound, prefix)
	upperBound = append(upperBound, 0xff)

	iter, err := s.kv(ctx).NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: upperBound,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create iterator: %w", err)
	}
	defer func() { _ = iter.Close() }()

	logs := make([]*model.Log, 0, 32)

	for iter.First(); iter.Valid(); iter.Next() {
		// Value is empty, we need to get the actual log data
		// Parse key to extract txIndex and logIndex
		// Key format: /index/logs/block/{blockNumber}/{txIndex}/{logIndex}
		key := string(iter.Key())
		var txIndex, logIndex uint
		if _, err := fmt.Sscanf(key[len(string(prefix)):], "%06d/%06d", &txIndex, &logIndex); err != nil {
			continue // Skip invalid keys
		}

		// Get log data
		logKey := LogKey(blockNumber, txIndex, logIndex)
		logData, closer, err := s.kv(ctx).Get(logKey)
		if err != nil {
			continue // Skip missing logs
		}

		log, err := decodeModelLog(logData)
		_ = closer.Close()
		if err != nil {
			continue // Skip invalid logs
		}

		logs = append(logs, log)
	}

	if err := iter.Error(); err != nil {
		return nil, fmt.Errorf("iterator error: %w", err)
	}

	return logs, nil
}

// GetLogsByAddress returns logs emitted by a specific contract
func (s *PebbleStorage) GetLogsByAddress(ctx context.Context, address common.Address, fromBlock, toBlock uint64) ([]*model.Log, error) {
	if err := s.ensureNotClosed(); err != nil {
		return nil, err
	}

	return s.getLogsByAddressRange(ctx, address, fromBlock, toBlock)
}

// GetLogsByTopic returns logs with a specific topic at a specific position
func (s *PebbleStorage) GetLogsByTopic(ctx context.Context, topic common.Hash, topicIndex int, fromBlock, toBlock uint64) ([]*model.Log, error) {
	if err := s.ensureNotClosed(); err != nil {
		return nil, err
	}

	if topicIndex < 0 || topicIndex > 3 {
		return nil, fmt.Errorf("invalid topic index: %d (must be 0-3)", topicIndex)
	}

	return s.getLogsByTopicRange(ctx, topic, topicIndex, fromBlock, toBlock)
}

// ========== Log Writer Methods ==========

// IndexLogs indexes logs from receipts
func (s *PebbleStorage) IndexLogs(ctx context.Context, logs []*model.Log) error {
	if err := s.ensureNotClosed(); err != nil {
		return err
	}
	if err := s.ensureNotReadOnly(); err != nil {
		return err
	}

	batch := s.newBatchCtx(ctx)
	defer func() { _ = batch.Close() }()

	// written holds the logs indexed earlier in this batch, so that a later
	// log at the same position replaces their index entries too.
	written := make(map[logPosition]*model.Log, len(logs))
	for _, log := range logs {
		if err := s.indexLogToBatch(ctx, batch, log, written); err != nil {
			return fmt.Errorf("failed to index log: %w", err)
		}
	}

	return batch.Commit()
}

// IndexLog indexes a single log
func (s *PebbleStorage) IndexLog(ctx context.Context, log *model.Log) error {
	if err := s.ensureNotClosed(); err != nil {
		return err
	}
	if err := s.ensureNotReadOnly(); err != nil {
		return err
	}

	batch := s.newBatchCtx(ctx)
	defer func() { _ = batch.Close() }()

	if err := s.indexLogToBatch(ctx, batch, log, nil); err != nil {
		return err
	}

	return batch.Commit()
}

// ========== Internal Helper Methods ==========

// logPosition identifies a log by its place in the chain.
type logPosition struct {
	block    uint64
	txIndex  uint
	logIndex uint
}

// sortLogsInChainOrder sorts logs by block number, transaction index and log
// index.
func sortLogsInChainOrder(logs []*model.Log) {
	sort.Slice(logs, func(i, j int) bool {
		a, b := logs[i], logs[j]
		if a.BlockNumber != b.BlockNumber {
			return a.BlockNumber < b.BlockNumber
		}
		if a.TxIndex != b.TxIndex {
			return a.TxIndex < b.TxIndex
		}
		return a.Index < b.Index
	})
}

// logIndexKeys returns the address and topic index keys of a log.
func logIndexKeys(log *model.Log) [][]byte {
	keys := [][]byte{LogAddressIndexKey(log.Address, log.BlockNumber, log.TxIndex, log.Index)}
	topicKeys := []func(common.Hash, uint64, uint, uint) []byte{
		LogTopic0IndexKey, LogTopic1IndexKey, LogTopic2IndexKey, LogTopic3IndexKey,
	}
	for i, topic := range log.Topics {
		if i >= len(topicKeys) {
			break
		}
		keys = append(keys, topicKeys[i](topic, log.BlockNumber, log.TxIndex, log.Index))
	}
	return keys
}

// deleteStaleLogIndexes deletes the address and topic index entries of the
// log previously stored at the position of log. written holds the logs
// indexed earlier in the same batch, which the store does not show yet; it
// may be nil.
func (s *PebbleStorage) deleteStaleLogIndexes(ctx context.Context, batch *pebbleBatch, log *model.Log, written map[logPosition]*model.Log) error {
	pos := logPosition{log.BlockNumber, log.TxIndex, log.Index}
	prev := written[pos]
	if prev == nil {
		data, closer, err := s.kv(ctx).Get(LogKey(log.BlockNumber, log.TxIndex, log.Index))
		if err == pebble.ErrNotFound {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to read stored log: %w", err)
		}
		prev, err = decodeModelLog(data)
		_ = closer.Close()
		if err != nil {
			return fmt.Errorf("failed to decode stored log: %w", err)
		}
	}
	for _, key := range logIndexKeys(prev) {
		if err := failed(batch.batch.Delete(key, nil)); err != nil {
			return fmt.Errorf("failed to delete stale log index: %w", err)
		}
	}
	return nil
}

// indexLogToBatch adds log indexing operations to a batch, replacing the
// index entries of a log previously stored at the same position. written
// (may be nil) collects the logs indexed in the batch.
func (s *PebbleStorage) indexLogToBatch(ctx context.Context, batch *pebbleBatch, log *model.Log, written map[logPosition]*model.Log) error {
	if log == nil {
		return fmt.Errorf("log cannot be nil")
	}

	if err := s.deleteStaleLogIndexes(ctx, batch, log, written); err != nil {
		return err
	}
	if written != nil {
		written[logPosition{log.BlockNumber, log.TxIndex, log.Index}] = log
	}

	// Encode log data
	encoded, err := EncodeLog(gethconv.LogToGeth(log))
	if err != nil {
		return fmt.Errorf("failed to encode log: %w", err)
	}

	// Store log data
	logKey := LogKey(log.BlockNumber, log.TxIndex, log.Index)
	if err := failed(batch.batch.Set(logKey, encoded, nil)); err != nil {
		return fmt.Errorf("failed to store log data: %w", err)
	}

	// Index by contract address
	addrKey := LogAddressIndexKey(log.Address, log.BlockNumber, log.TxIndex, log.Index)
	if err := failed(batch.batch.Set(addrKey, []byte{1}, nil)); err != nil {
		return fmt.Errorf("failed to store address index: %w", err)
	}

	// Index by topics
	if len(log.Topics) > 0 {
		topic0Key := LogTopic0IndexKey(log.Topics[0], log.BlockNumber, log.TxIndex, log.Index)
		if err := failed(batch.batch.Set(topic0Key, []byte{1}, nil)); err != nil {
			return fmt.Errorf("failed to store topic0 index: %w", err)
		}
	}
	if len(log.Topics) > 1 {
		topic1Key := LogTopic1IndexKey(log.Topics[1], log.BlockNumber, log.TxIndex, log.Index)
		if err := failed(batch.batch.Set(topic1Key, []byte{1}, nil)); err != nil {
			return fmt.Errorf("failed to store topic1 index: %w", err)
		}
	}
	if len(log.Topics) > 2 {
		topic2Key := LogTopic2IndexKey(log.Topics[2], log.BlockNumber, log.TxIndex, log.Index)
		if err := failed(batch.batch.Set(topic2Key, []byte{1}, nil)); err != nil {
			return fmt.Errorf("failed to store topic2 index: %w", err)
		}
	}
	if len(log.Topics) > 3 {
		topic3Key := LogTopic3IndexKey(log.Topics[3], log.BlockNumber, log.TxIndex, log.Index)
		if err := failed(batch.batch.Set(topic3Key, []byte{1}, nil)); err != nil {
			return fmt.Errorf("failed to store topic3 index: %w", err)
		}
	}

	// Index by block
	blockKey := LogBlockIndexKey(log.BlockNumber, log.TxIndex, log.Index)
	if err := failed(batch.batch.Set(blockKey, []byte{1}, nil)); err != nil {
		return fmt.Errorf("failed to store block index: %w", err)
	}

	return nil
}

// getLogsByAddressRange retrieves logs by address within a block range
func (s *PebbleStorage) getLogsByAddressRange(ctx context.Context, address common.Address, fromBlock, toBlock uint64) ([]*model.Log, error) {
	prefix := LogAddressIndexKeyPrefix(address)

	// Create iterator with block range bounds
	startKey := LogAddressIndexKey(address, fromBlock, 0, 0)
	endKey := LogAddressIndexKey(address, toBlock+1, 0, 0)

	iter, err := s.newCtxIter(ctx, &pebble.IterOptions{
		LowerBound: startKey,
		UpperBound: endKey,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create iterator: %w", err)
	}
	defer func() { _ = iter.Close() }()

	logs := make([]*model.Log, 0, 32)

	for iter.First(); iter.Valid(); iter.Next() {
		// Parse key to extract block, tx, log indexes
		key := string(iter.Key())
		var blockNum uint64
		var txIndex, logIndex uint
		if _, err := fmt.Sscanf(key[len(string(prefix)):], "%020d/%06d/%06d", &blockNum, &txIndex, &logIndex); err != nil {
			continue
		}

		// Get log data
		logKey := LogKey(blockNum, txIndex, logIndex)
		logData, closer, err := s.kv(ctx).Get(logKey)
		if err != nil {
			continue
		}

		log, err := decodeModelLog(logData)
		_ = closer.Close()
		if err != nil {
			continue
		}

		logs = append(logs, log)
	}

	if err := iter.Error(); err != nil {
		return nil, fmt.Errorf("iterator error: %w", err)
	}

	return logs, nil
}

// getLogsByTopicRange retrieves logs by topic within a block range
func (s *PebbleStorage) getLogsByTopicRange(ctx context.Context, topic common.Hash, topicIndex int, fromBlock, toBlock uint64) ([]*model.Log, error) {
	var prefix []byte
	var startKey, endKey []byte

	switch topicIndex {
	case 0:
		prefix = LogTopic0IndexKeyPrefix(topic)
		startKey = LogTopic0IndexKey(topic, fromBlock, 0, 0)
		endKey = LogTopic0IndexKey(topic, toBlock+1, 0, 0)
	case 1:
		prefix = LogTopic1IndexKeyPrefix(topic)
		startKey = LogTopic1IndexKey(topic, fromBlock, 0, 0)
		endKey = LogTopic1IndexKey(topic, toBlock+1, 0, 0)
	case 2:
		prefix = LogTopic2IndexKeyPrefix(topic)
		startKey = LogTopic2IndexKey(topic, fromBlock, 0, 0)
		endKey = LogTopic2IndexKey(topic, toBlock+1, 0, 0)
	case 3:
		prefix = LogTopic3IndexKeyPrefix(topic)
		startKey = LogTopic3IndexKey(topic, fromBlock, 0, 0)
		endKey = LogTopic3IndexKey(topic, toBlock+1, 0, 0)
	default:
		return nil, fmt.Errorf("invalid topic index: %d", topicIndex)
	}

	iter, err := s.newCtxIter(ctx, &pebble.IterOptions{
		LowerBound: startKey,
		UpperBound: endKey,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create iterator: %w", err)
	}
	defer func() { _ = iter.Close() }()

	logs := make([]*model.Log, 0, 32)

	for iter.First(); iter.Valid(); iter.Next() {
		// Parse key to extract block, tx, log indexes
		key := string(iter.Key())
		var blockNum uint64
		var txIndex, logIndex uint
		if _, err := fmt.Sscanf(key[len(string(prefix)):], "%020d/%06d/%06d", &blockNum, &txIndex, &logIndex); err != nil {
			continue
		}

		// Get log data
		logKey := LogKey(blockNum, txIndex, logIndex)
		logData, closer, err := s.kv(ctx).Get(logKey)
		if err != nil {
			continue
		}

		log, err := decodeModelLog(logData)
		_ = closer.Close()
		if err != nil {
			continue
		}

		logs = append(logs, log)
	}

	if err := iter.Error(); err != nil {
		return nil, fmt.Errorf("iterator error: %w", err)
	}

	return logs, nil
}

// filterLogsByTopics filters logs by topic criteria
func (s *PebbleStorage) filterLogsByTopics(logs []*model.Log, topics [][]common.Hash) []*model.Log {
	if len(topics) == 0 {
		return logs
	}

	filtered := make([]*model.Log, 0, len(logs))

	for _, log := range logs {
		if s.matchesTopicFilter(log, topics) {
			filtered = append(filtered, log)
		}
	}

	return filtered
}

// filterLogsByAddresses filters logs by contract addresses
func (s *PebbleStorage) filterLogsByAddresses(logs []*model.Log, addresses []common.Address) []*model.Log {
	if len(addresses) == 0 {
		return logs
	}

	filtered := make([]*model.Log, 0, len(logs))
	addressMap := make(map[common.Address]bool)
	for _, addr := range addresses {
		addressMap[addr] = true
	}

	for _, log := range logs {
		if addressMap[log.Address] {
			filtered = append(filtered, log)
		}
	}

	return filtered
}

// matchesTopicFilter checks if a log matches the topic filter
func (s *PebbleStorage) matchesTopicFilter(log *model.Log, topicFilter [][]common.Hash) bool {
	for i, topicOptions := range topicFilter {
		if len(topicOptions) == 0 {
			// nil means "any value" for this position
			continue
		}

		if i >= len(log.Topics) {
			// Log doesn't have enough topics
			return false
		}

		// Check if log's topic at position i matches any of the options
		matched := false
		for _, option := range topicOptions {
			if log.Topics[i] == option {
				matched = true
				break
			}
		}

		if !matched {
			return false
		}
	}

	return true
}

// decodeModelLog decodes a stored log. Logs are stored in go-ethereum's
// encoding (EncodeLog).
func decodeModelLog(data []byte) (*model.Log, error) {
	l, err := DecodeLog(data)
	if err != nil {
		return nil, err
	}
	return gethconv.LogFromGeth(l), nil
}
