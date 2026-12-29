package api

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/x/stablenet/consensus"
	"github.com/ethereum/go-ethereum/common"
	gql "github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// resolveWBFTBlockExtra resolves WBFT consensus metadata for a block by number
func (s *Schema) resolveWBFTBlockExtra(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	numberStr, ok := p.Args["blockNumber"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid block number")
	}

	number, err := strconv.ParseUint(numberStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid block number format: %w", err)
	}

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	extra, err := wbftReader.GetWBFTBlockExtra(ctx, number)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		s.logger.Error("failed to get WBFT block extra",
			zap.Uint64("blockNumber", number),
			zap.Error(err))
		return nil, err
	}

	return s.wbftBlockExtraToMap(extra), nil
}

// resolveWBFTBlockExtraByHash resolves WBFT consensus metadata for a block by hash
func (s *Schema) resolveWBFTBlockExtraByHash(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	hashStr, ok := p.Args["blockHash"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid block hash")
	}

	hash := common.HexToHash(hashStr)

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	extra, err := wbftReader.GetWBFTBlockExtraByHash(ctx, hash)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		s.logger.Error("failed to get WBFT block extra by hash",
			zap.String("blockHash", hashStr),
			zap.Error(err))
		return nil, err
	}

	return s.wbftBlockExtraToMap(extra), nil
}

// resolveEpochInfo resolves epoch information for a specific epoch
func (s *Schema) resolveEpochInfo(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	epochNumberStr, ok := p.Args["epochNumber"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid epoch number")
	}

	epochNumber, err := strconv.ParseUint(epochNumberStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid epoch number format: %w", err)
	}

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	epochInfo, err := wbftReader.GetEpochInfo(ctx, epochNumber)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		s.logger.Error("failed to get epoch info",
			zap.Uint64("epochNumber", epochNumber),
			zap.Error(err))
		return nil, err
	}

	return s.epochInfoResult(ctx, wbftReader, epochInfo)
}

// epochInfoResult is epochInfoToMap with the validator count of the epoch
// before and the time of the epoch boundary block, each left out when it is
// not stored.
func (s *Schema) epochInfoResult(ctx context.Context, reader consensus.WBFTReader, info *consensus.EpochInfo) (map[string]interface{}, error) {
	result := s.epochInfoToMap(info)

	if info.EpochNumber > 0 {
		prevEpoch, err := reader.GetEpochInfo(ctx, info.EpochNumber-1)
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return nil, fmt.Errorf("get epoch info %d: %w", info.EpochNumber-1, err)
		}
		if err == nil && prevEpoch != nil {
			result["previousEpochValidatorCount"] = len(prevEpoch.Validators)
		}
	}

	if err := s.addBlockTime(ctx, result, info.BlockNumber); err != nil {
		return nil, err
	}
	return result, nil
}

// addBlockTime sets the timestamp of result to that of the block at number,
// if it is stored.
func (s *Schema) addBlockTime(ctx context.Context, result map[string]interface{}, number uint64) error {
	block, err := s.storage.GetBlock(ctx, number)
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return fmt.Errorf("get block %d: %w", number, err)
	}
	if err == nil && block != nil {
		result["timestamp"] = fmt.Sprintf("%d", block.Time)
	}
	return nil
}

// resolveLatestEpochInfo resolves the most recent epoch information
func (s *Schema) resolveLatestEpochInfo(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	epochInfo, err := wbftReader.GetLatestEpochInfo(ctx)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		s.logger.Error("failed to get latest epoch info",
			zap.Error(err))
		return nil, err
	}

	return s.epochInfoResult(ctx, wbftReader, epochInfo)
}

// resolveEpochs resolves a paginated list of epochs
func (s *Schema) resolveEpochs(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	limit, offset := graphql.Pagination(p, 0)

	epochs, totalCount, err := wbftReader.GetEpochsList(ctx, limit, offset)
	if err != nil {
		s.logger.Error("failed to get epochs list", zap.Error(err))
		return nil, err
	}

	nodes := make([]interface{}, len(epochs))
	for i, epoch := range epochs {
		node := map[string]interface{}{
			"epochNumber":    fmt.Sprintf("%d", epoch.EpochNumber),
			"blockNumber":    fmt.Sprintf("%d", epoch.BlockNumber),
			"validatorCount": len(epoch.Validators),
			"candidateCount": len(epoch.Candidates),
		}

		// Fetch timestamp from the epoch boundary block
		if err := s.addBlockTime(ctx, node, epoch.BlockNumber); err != nil {
			return nil, err
		}

		nodes[i] = node
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": totalCount,
		"pageInfo": map[string]interface{}{
			"hasNextPage":     len(epochs) == limit,
			"hasPreviousPage": offset > 0,
		},
	}, nil
}

// resolveValidatorSigningStats resolves signing statistics for a specific validator
func (s *Schema) resolveValidatorSigningStats(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	validatorAddrStr, ok := p.Args["validatorAddress"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid validator address")
	}

	fromBlockStr, ok := p.Args["fromBlock"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid fromBlock")
	}

	toBlockStr, ok := p.Args["toBlock"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid toBlock")
	}

	validatorAddr := common.HexToAddress(validatorAddrStr)
	fromBlock, err := strconv.ParseUint(fromBlockStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid fromBlock format: %w", err)
	}

	toBlock, err := strconv.ParseUint(toBlockStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid toBlock format: %w", err)
	}

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	stats, err := wbftReader.GetValidatorSigningStats(ctx, validatorAddr, fromBlock, toBlock)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		s.logger.Error("failed to get validator signing stats",
			zap.String("validatorAddress", validatorAddrStr),
			zap.Uint64("fromBlock", fromBlock),
			zap.Uint64("toBlock", toBlock),
			zap.Error(err))
		return nil, err
	}

	return s.validatorSigningStatsToMap(stats), nil
}

// resolveAllValidatorsSigningStats resolves signing statistics for all validators in a block range
func (s *Schema) resolveAllValidatorsSigningStats(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	fromBlockStr, ok := p.Args["fromBlock"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid fromBlock")
	}

	toBlockStr, ok := p.Args["toBlock"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid toBlock")
	}

	fromBlock, err := strconv.ParseUint(fromBlockStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid fromBlock format: %w", err)
	}

	toBlock, err := strconv.ParseUint(toBlockStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid toBlock format: %w", err)
	}

	// Get pagination parameters
	limit := constants.DefaultPaginationLimit
	offset := 0
	if pagination, ok := p.Args["pagination"].(map[string]interface{}); ok {
		if l, ok := pagination["limit"].(int); ok && l > 0 {
			if l > constants.DefaultMaxPaginationLimit {
				limit = constants.DefaultMaxPaginationLimit
			} else {
				limit = l
			}
		}
		if o, ok := pagination["offset"].(int); ok && o >= 0 {
			offset = o
		}
	}

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	statsList, err := wbftReader.GetAllValidatorsSigningStats(ctx, fromBlock, toBlock, limit, offset)
	if err != nil {
		s.logger.Error("failed to get all validators signing stats",
			zap.Uint64("fromBlock", fromBlock),
			zap.Uint64("toBlock", toBlock),
			zap.Error(err))
		return nil, err
	}

	// Convert to maps
	nodes := make([]interface{}, len(statsList))
	for i, stats := range statsList {
		nodes[i] = s.validatorSigningStatsToMap(stats)
	}

	// For simplicity, return total count as length of nodes
	// In production, you might want to query the actual total count
	totalCount := len(nodes)

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": totalCount,
		"pageInfo": map[string]interface{}{
			"hasNextPage":     len(nodes) == limit,
			"hasPreviousPage": offset > 0,
		},
	}, nil
}

// resolveValidatorSigningActivity resolves detailed signing activity for a specific validator
func (s *Schema) resolveValidatorSigningActivity(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	validatorAddrStr, ok := p.Args["validatorAddress"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid validator address")
	}

	fromBlockStr, ok := p.Args["fromBlock"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid fromBlock")
	}

	toBlockStr, ok := p.Args["toBlock"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid toBlock")
	}

	validatorAddr := common.HexToAddress(validatorAddrStr)
	fromBlock, err := strconv.ParseUint(fromBlockStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid fromBlock format: %w", err)
	}

	toBlock, err := strconv.ParseUint(toBlockStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid toBlock format: %w", err)
	}

	// Get pagination parameters
	limit := constants.DefaultPaginationLimit
	offset := 0
	if pagination, ok := p.Args["pagination"].(map[string]interface{}); ok {
		if l, ok := pagination["limit"].(int); ok && l > 0 {
			if l > constants.DefaultMaxPaginationLimit {
				limit = constants.DefaultMaxPaginationLimit
			} else {
				limit = l
			}
		}
		if o, ok := pagination["offset"].(int); ok && o >= 0 {
			offset = o
		}
	}

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	activities, err := wbftReader.GetValidatorSigningActivity(ctx, validatorAddr, fromBlock, toBlock, limit, offset)
	if err != nil {
		s.logger.Error("failed to get validator signing activity",
			zap.String("validatorAddress", validatorAddrStr),
			zap.Uint64("fromBlock", fromBlock),
			zap.Uint64("toBlock", toBlock),
			zap.Error(err))
		return nil, err
	}

	// Convert to maps
	nodes := make([]interface{}, len(activities))
	for i, activity := range activities {
		nodes[i] = s.validatorSigningActivityToMap(activity)
	}

	totalCount := len(nodes)

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": totalCount,
		"pageInfo": map[string]interface{}{
			"hasNextPage":     len(nodes) == limit,
			"hasPreviousPage": offset > 0,
		},
	}, nil
}

// resolveBlockSigners resolves list of validators who signed a specific block
func (s *Schema) resolveBlockSigners(p gql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	numberStr, ok := p.Args["blockNumber"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid block number")
	}

	number, err := strconv.ParseUint(numberStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid block number format: %w", err)
	}

	// Check if storage implements WBFTReader
	wbftReader, ok := s.storage.(consensus.WBFTReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support WBFT metadata")
	}

	preparers, committers, err := wbftReader.GetBlockSigners(ctx, number)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		s.logger.Error("failed to get block signers",
			zap.Uint64("blockNumber", number),
			zap.Error(err))
		return nil, err
	}

	// Convert addresses to hex strings
	preparersHex := make([]string, len(preparers))
	for i, addr := range preparers {
		preparersHex[i] = addr.Hex()
	}

	committersHex := make([]string, len(committers))
	for i, addr := range committers {
		committersHex[i] = addr.Hex()
	}

	return map[string]interface{}{
		"blockNumber": fmt.Sprintf("%d", number),
		"preparers":   preparersHex,
		"committers":  committersHex,
	}, nil
}

// ========== Helper mapper functions ==========

// wbftBlockExtraToMap converts WBFTBlockExtra to a map
func (s *Schema) wbftBlockExtraToMap(extra *consensus.WBFTBlockExtra) map[string]interface{} {
	m := map[string]interface{}{
		"blockNumber":  fmt.Sprintf("%d", extra.BlockNumber),
		"blockHash":    extra.BlockHash.Hex(),
		"randaoReveal": fmt.Sprintf("0x%x", extra.RandaoReveal),
		"prevRound":    int(extra.PrevRound),
		"round":        int(extra.Round),
		"timestamp":    fmt.Sprintf("%d", extra.Timestamp),
	}

	if extra.PrevPreparedSeal != nil {
		m["prevPreparedSeal"] = s.wbftAggregatedSealToMap(extra.PrevPreparedSeal)
	}

	if extra.PrevCommittedSeal != nil {
		m["prevCommittedSeal"] = s.wbftAggregatedSealToMap(extra.PrevCommittedSeal)
	}

	if extra.PreparedSeal != nil {
		m["preparedSeal"] = s.wbftAggregatedSealToMap(extra.PreparedSeal)
	}

	if extra.CommittedSeal != nil {
		m["committedSeal"] = s.wbftAggregatedSealToMap(extra.CommittedSeal)
	}

	if extra.GasTip != nil {
		m["gasTip"] = extra.GasTip.String()
	}

	if extra.EpochInfo != nil {
		m["epochInfo"] = s.epochInfoToMap(extra.EpochInfo)
	}

	return m
}

// wbftAggregatedSealToMap converts WBFTAggregatedSeal to a map
func (s *Schema) wbftAggregatedSealToMap(seal *consensus.WBFTAggregatedSeal) map[string]interface{} {
	return map[string]interface{}{
		"sealers":   fmt.Sprintf("0x%x", seal.Sealers),
		"signature": fmt.Sprintf("0x%x", seal.Signature),
	}
}

// epochInfoToMap converts EpochInfo to a map
func (s *Schema) epochInfoToMap(info *consensus.EpochInfo) map[string]interface{} {
	candidates := make([]interface{}, len(info.Candidates))
	for i, c := range info.Candidates {
		candidates[i] = map[string]interface{}{
			"address":   c.Address.Hex(),
			"diligence": fmt.Sprintf("%d", c.Diligence),
		}
	}

	validators := make([]int, len(info.Validators))
	for i, v := range info.Validators {
		validators[i] = int(v)
	}

	blsPublicKeys := make([]string, len(info.BLSPublicKeys))
	for i, key := range info.BLSPublicKeys {
		blsPublicKeys[i] = fmt.Sprintf("0x%x", key)
	}

	return map[string]interface{}{
		"epochNumber":    fmt.Sprintf("%d", info.EpochNumber),
		"blockNumber":    fmt.Sprintf("%d", info.BlockNumber),
		"candidates":     candidates,
		"validators":     validators,
		"blsPublicKeys":  blsPublicKeys,
		"validatorCount": len(info.Validators),
		"candidateCount": len(info.Candidates),
	}
}

// validatorSigningStatsToMap converts ValidatorSigningStats to a map
func (s *Schema) validatorSigningStatsToMap(stats *consensus.ValidatorSigningStats) map[string]interface{} {
	return map[string]interface{}{
		"validatorAddress": stats.ValidatorAddress.Hex(),
		"validatorIndex":   int(stats.ValidatorIndex),
		"prepareSignCount": fmt.Sprintf("%d", stats.PrepareSignCount),
		"prepareMissCount": fmt.Sprintf("%d", stats.PrepareMissCount),
		"commitSignCount":  fmt.Sprintf("%d", stats.CommitSignCount),
		"commitMissCount":  fmt.Sprintf("%d", stats.CommitMissCount),
		"fromBlock":        fmt.Sprintf("%d", stats.FromBlock),
		"toBlock":          fmt.Sprintf("%d", stats.ToBlock),
		"signingRate":      stats.SigningRate,
		"blocksProposed":   fmt.Sprintf("%d", stats.BlocksProposed),
		"totalBlocks":      fmt.Sprintf("%d", stats.TotalBlocks),
		"proposalRate":     stats.ProposalRate,
	}
}

// validatorSigningActivityToMap converts ValidatorSigningActivity to a map
func (s *Schema) validatorSigningActivityToMap(activity *consensus.ValidatorSigningActivity) map[string]interface{} {
	return map[string]interface{}{
		"blockNumber":      fmt.Sprintf("%d", activity.BlockNumber),
		"blockHash":        activity.BlockHash.Hex(),
		"validatorAddress": activity.ValidatorAddress.Hex(),
		"validatorIndex":   int(activity.ValidatorIndex),
		"signedPrepare":    activity.SignedPrepare,
		"signedCommit":     activity.SignedCommit,
		"round":            int(activity.Round),
		"timestamp":        fmt.Sprintf("%d", activity.Timestamp),
	}
}
