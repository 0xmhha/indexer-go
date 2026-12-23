package graphql

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// resolveSetCodeAuthorization resolves a specific SetCode authorization by tx hash and auth index
func (s *Schema) resolveSetCodeAuthorization(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	txHashStr, err := argRequired[string](p.Args, "txHash", "invalid txHash")
	if err != nil {
		return nil, err
	}

	authIndex, err := argRequired[int](p.Args, "authIndex", "invalid authIndex")
	if err != nil {
		return nil, err
	}

	txHash := argHashLenient(txHashStr)

	setCodeReader := s.storage

	// Get all authorizations for this tx and find the one with matching index
	records, err := setCodeReader.GetSetCodeAuthorizationsByTx(ctx, txHash)
	if err != nil {
		s.logger.Error("failed to get SetCode authorization",
			zap.String("txHash", txHashStr),
			zap.Int("authIndex", authIndex),
			zap.Error(err))
		return nil, err
	}

	for _, record := range records {
		if record.AuthIndex == authIndex {
			return s.setCodeAuthorizationToMap(record), nil
		}
	}

	return nil, nil // Not found
}

// resolveSetCodeAuthorizationsByTx resolves all SetCode authorizations in a transaction
func (s *Schema) resolveSetCodeAuthorizationsByTx(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	txHashStr, err := argRequired[string](p.Args, "txHash", "invalid txHash")
	if err != nil {
		return nil, err
	}

	txHash := argHashLenient(txHashStr)

	setCodeReader := s.storage

	records, err := setCodeReader.GetSetCodeAuthorizationsByTx(ctx, txHash)
	if err != nil {
		s.logger.Error("failed to get SetCode authorizations by tx",
			zap.String("txHash", txHashStr),
			zap.Error(err))
		return nil, err
	}

	result := make([]interface{}, len(records))
	for i, record := range records {
		result[i] = s.setCodeAuthorizationToMap(record)
	}

	return result, nil
}

// resolveSetCodeAuthorizationsByTarget resolves SetCode authorizations where address is the target
func (s *Schema) resolveSetCodeAuthorizationsByTarget(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	targetStr, err := argRequired[string](p.Args, "target", "invalid target address")
	if err != nil {
		return nil, err
	}

	target := argAddressLenient(targetStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	setCodeReader := s.storage

	records, next, err := setCodeReader.GetSetCodeAuthorizationsByTarget(ctx, target, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		s.logger.Error("failed to get SetCode authorizations by target",
			zap.String("target", targetStr),
			zap.Error(err))
		return nil, err
	}

	nodes := make([]interface{}, len(records))
	for i, record := range records {
		nodes[i] = s.setCodeAuthorizationToMap(record)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(records), // Note: This is the count of returned records, not total
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveSetCodeAuthorizationsByAuthority resolves SetCode authorizations where address is the authority
func (s *Schema) resolveSetCodeAuthorizationsByAuthority(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	authorityStr, err := argRequired[string](p.Args, "authority", "invalid authority address")
	if err != nil {
		return nil, err
	}

	authority := argAddressLenient(authorityStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	setCodeReader := s.storage

	records, next, err := setCodeReader.GetSetCodeAuthorizationsByAuthority(ctx, authority, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		s.logger.Error("failed to get SetCode authorizations by authority",
			zap.String("authority", authorityStr),
			zap.Error(err))
		return nil, err
	}

	nodes := make([]interface{}, len(records))
	for i, record := range records {
		nodes[i] = s.setCodeAuthorizationToMap(record)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(records),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveAddressSetCodeInfo resolves SetCode information for an address
func (s *Schema) resolveAddressSetCodeInfo(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	setCodeReader := s.storage

	// Get delegation state
	delegationState, err := setCodeReader.GetAddressDelegationState(ctx, address)
	if err != nil {
		s.logger.Warn("failed to get delegation state",
			zap.String("address", addressStr),
			zap.Error(err))
		// Continue with default values
	}

	// Get stats
	stats, err := setCodeReader.GetAddressSetCodeStats(ctx, address)
	if err != nil {
		s.logger.Warn("failed to get SetCode stats",
			zap.String("address", addressStr),
			zap.Error(err))
		// Continue with default values
	}

	result := map[string]interface{}{
		"address":               addressStr,
		"hasDelegation":         false,
		"delegationTarget":      nil,
		"asTargetCount":         0,
		"asAuthorityCount":      0,
		"lastActivityBlock":     nil,
		"lastActivityTimestamp": nil,
	}

	if delegationState != nil {
		result["hasDelegation"] = delegationState.HasDelegation
		if delegationState.DelegationTarget != nil {
			result["delegationTarget"] = delegationState.DelegationTarget.Hex()
		}
	}

	if stats != nil {
		result["asTargetCount"] = stats.AsTargetCount
		result["asAuthorityCount"] = stats.AsAuthorityCount
		if stats.LastActivityBlock > 0 {
			result["lastActivityBlock"] = strconv.FormatUint(stats.LastActivityBlock, 10)
		}
	}

	return result, nil
}

// resolveSetCodeTransactionsInBlock resolves SetCode transactions in a specific block
func (s *Schema) resolveSetCodeTransactionsInBlock(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	blockNumberStr, err := argRequired[string](p.Args, "blockNumber", "invalid blockNumber")
	if err != nil {
		return nil, err
	}

	blockNumber, err := argUint("blockNumber", blockNumberStr, "invalid blockNumber format")
	if err != nil {
		return nil, err
	}

	setCodeReader := s.storage

	records, err := setCodeReader.GetSetCodeAuthorizationsByBlock(ctx, blockNumber)
	if err != nil {
		s.logger.Error("failed to get SetCode authorizations by block",
			zap.Uint64("blockNumber", blockNumber),
			zap.Error(err))
		return nil, err
	}

	// Collect unique transaction hashes
	txHashes := make(map[common.Hash]bool)
	for _, record := range records {
		txHashes[record.TxHash] = true
	}

	// Fetch transactions
	result := make([]interface{}, 0, len(txHashes))
	blockTimestamps := make(map[uint64]string)
	for txHash := range txHashes {
		tx, location, err := s.storage.GetTransaction(ctx, txHash)
		if err != nil {
			s.logger.Warn("failed to get transaction",
				zap.String("txHash", txHash.Hex()),
				zap.Error(err))
			continue
		}
		if tx != nil {
			txMap := s.transactionToMap(tx, location)
			if location != nil {
				if ts, ok := blockTimestamps[location.BlockHeight]; ok {
					txMap["blockTimestamp"] = ts
				} else {
					block, blockErr := s.storage.GetBlock(ctx, location.BlockHeight)
					if blockErr == nil && block != nil {
						ts = fmt.Sprintf("%d", block.Time)
						blockTimestamps[location.BlockHeight] = ts
						txMap["blockTimestamp"] = ts
					}
				}
			}
			result = append(result, txMap)
		}
	}

	return result, nil
}

// resolveRecentSetCodeTransactions resolves recent SetCode transactions
func (s *Schema) resolveRecentSetCodeTransactions(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	limit := 10
	if l, ok := p.Args["limit"].(int); ok && l > 0 {
		limit = l
		if limit > 100 {
			limit = 100
		}
	}

	setCodeReader := s.storage

	records, err := setCodeReader.GetRecentSetCodeAuthorizations(ctx, limit*2)
	if err != nil {
		s.logger.Error("failed to get recent SetCode authorizations",
			zap.Error(err))
		return nil, err
	}

	// Collect unique transaction hashes (up to limit)
	txHashes := make([]common.Hash, 0, limit)
	seen := make(map[common.Hash]bool)
	for _, record := range records {
		if !seen[record.TxHash] {
			seen[record.TxHash] = true
			txHashes = append(txHashes, record.TxHash)
			if len(txHashes) >= limit {
				break
			}
		}
	}

	// Fetch transactions
	result := make([]interface{}, 0, len(txHashes))
	blockTimestamps2 := make(map[uint64]string)
	for _, txHash := range txHashes {
		tx, location, err := s.storage.GetTransaction(ctx, txHash)
		if err != nil {
			s.logger.Warn("failed to get transaction",
				zap.String("txHash", txHash.Hex()),
				zap.Error(err))
			continue
		}
		if tx != nil {
			txMap := s.transactionToMap(tx, location)
			if location != nil {
				if ts, ok := blockTimestamps2[location.BlockHeight]; ok {
					txMap["blockTimestamp"] = ts
				} else {
					block, blockErr := s.storage.GetBlock(ctx, location.BlockHeight)
					if blockErr == nil && block != nil {
						ts = fmt.Sprintf("%d", block.Time)
						blockTimestamps2[location.BlockHeight] = ts
						txMap["blockTimestamp"] = ts
					}
				}
			}
			result = append(result, txMap)
		}
	}

	return result, nil
}

// resolveSetCodeTransactionCount resolves the total count of SetCode transactions
func (s *Schema) resolveSetCodeTransactionCount(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	setCodeReader := s.storage

	count, err := setCodeReader.GetSetCodeTransactionCount(ctx)
	if err != nil {
		s.logger.Error("failed to get SetCode transaction count",
			zap.Error(err))
		return nil, err
	}

	return count, nil
}

// setCodeAuthorizationToMap converts a SetCodeAuthorizationRecord to a GraphQL map
func (s *Schema) setCodeAuthorizationToMap(record *port.SetCodeAuthorizationRecord) map[string]interface{} {
	result := map[string]interface{}{
		"txHash":             record.TxHash.Hex(),
		"blockNumber":        strconv.FormatUint(record.BlockNumber, 10),
		"blockHash":          record.BlockHash.Hex(),
		"transactionIndex":   int(record.TxIndex),
		"authorizationIndex": record.AuthIndex,
		"chainId":            record.ChainID.String(),
		"address":            record.TargetAddress.Hex(),
		"nonce":              strconv.FormatUint(record.Nonce, 10),
		"yParity":            int(record.YParity),
		"r":                  "0x" + record.R.Text(16),
		"s":                  "0x" + record.S.Text(16),
		"applied":            record.Applied,
		"timestamp":          strconv.FormatInt(record.Timestamp.Unix(), 10),
	}

	if record.AuthorityAddress != (common.Address{}) {
		result["authority"] = record.AuthorityAddress.Hex()
	}

	if record.Error != "" && record.Error != port.SetCodeErrNone {
		result["error"] = record.Error
	}

	return result
}
