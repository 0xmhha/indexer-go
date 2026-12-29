package graphql

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sync"

	"github.com/0xmhha/indexer-go/internal/api/executioncalls"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// ========== Address Overview Resolver ==========

// resolveAddressOverview returns comprehensive summary of an address. Every
// value is a function the default resolver calls only when its field is
// selected, so a field costs its reads only when asked for. The stored values
// are read with the request's context, so from one query snapshot.
func (s *Schema) resolveAddressOverview(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)
	addressReader, hasAddressReader := s.storage.(port.AddressIndexReader)

	// Reads that several fields share run once.
	creation := sync.OnceValue(func() *port.ContractCreation {
		if !hasAddressReader {
			return nil
		}
		c, err := addressReader.GetContractCreation(ctx, address)
		if err != nil {
			return nil
		}
		return c
	})
	history := sync.OnceValue(func() addressHistory { return s.addressHistory(ctx, address) })
	metadata := sync.OnceValue(func() *port.TokenMetadata {
		m, err := s.storage.GetTokenMetadata(ctx, address)
		if err != nil {
			return nil
		}
		return m
	})
	delegation := sync.OnceValue(func() *port.AddressDelegationState {
		d, err := s.storage.GetAddressDelegationState(ctx, address)
		if err != nil {
			return nil
		}
		return d
	})
	setCode := sync.OnceValue(func() *port.AddressSetCodeStats {
		st, err := s.storage.GetAddressSetCodeStats(ctx, address)
		if err != nil {
			return nil
		}
		return st
	})
	blockTime := func(height uint64) interface{} {
		if height == 0 {
			return nil
		}
		block, err := s.storage.GetBlock(ctx, height)
		if err != nil || block == nil {
			return nil
		}
		return fmt.Sprintf("%d", block.Time)
	}

	// field makes a value read once however often an overview selects it
	// (aliases). The default resolver calls a property only when its type is
	// exactly func() interface{}, which this returns.
	field := func(read func() interface{}) func() interface{} { return sync.OnceValue(read) }
	// fromNode asks the node now, or, inside the snapshot of a split query,
	// defers the question (node_split.go).
	deferring := deferredReads(ctx) != nil
	fromNode := func(name string, placeholder interface{}, ask func(context.Context) interface{}) interface{} {
		if !deferring {
			return ask(ctx)
		}
		return deferredValue{read: nodeRead{address: address.Hex(), field: name}, placeholder: placeholder, ask: ask}
	}
	return map[string]interface{}{
		"address": addressStr,
		"balance": field(func() interface{} {
			balance, err := s.storage.GetAddressBalance(ctx, address, 0) // 0 = latest
			if err != nil {
				return "0"
			}
			return balance.String()
		}),
		// The bytecode check through RPC covers system contracts and
		// contracts deployed before indexing started.
		"isContract": field(func() interface{} {
			if creation() != nil {
				return true
			}
			if s.rpcProxy == nil {
				return false
			}
			return fromNode("isContract", false, func(ctx context.Context) interface{} {
				code, err := s.rpcProxy.GetCode(ctx, &rpcproxy.CodeRequest{Address: address})
				return err == nil && code != nil && code.IsContract
			})
		}),
		"contractInfo": field(func() interface{} {
			if c := creation(); c != nil {
				return s.contractCreationToMapWithName(ctx, c)
			}
			return nil
		}),
		"internalTxCount": field(func() interface{} {
			if !hasAddressReader {
				return 0
			}
			// Not a count: how many of the two directions have any.
			count := 0
			for _, isFrom := range []bool{true, false} {
				txs, _, _ := addressReader.GetInternalTransactionsByAddress(ctx, address, isFrom, port.FirstPage(1))
				if len(txs) > 0 {
					count++
				}
			}
			return count
		}),
		"erc20TokenCount": field(func() interface{} {
			if !hasAddressReader {
				return 0
			}
			tokens := make(map[common.Address]bool)
			for _, isFrom := range []bool{true, false} {
				transfers, _, _ := addressReader.GetERC20TransfersByAddress(ctx, address, isFrom, port.FirstPage(1000))
				for _, t := range transfers {
					tokens[t.ContractAddress] = true
				}
			}
			return len(tokens)
		}),
		"erc721TokenCount": field(func() interface{} {
			if !hasAddressReader {
				return 0
			}
			tokens := make(map[common.Address]bool)
			for _, isFrom := range []bool{true, false} {
				transfers, _, _ := addressReader.GetERC721TransfersByAddress(ctx, address, isFrom, port.FirstPage(1000))
				for _, t := range transfers {
					tokens[t.ContractAddress] = true
				}
			}
			return len(tokens)
		}),
		"transactionCount": field(func() interface{} { return history().total }),
		"sentCount":        field(func() interface{} { return history().sent }),
		"receivedCount":    field(func() interface{} { return history().received }),
		"firstSeen":        field(func() interface{} { return blockTime(history().first) }),
		"lastSeen":         field(func() interface{} { return blockTime(history().last) }),
		"verificationInfo": field(func() interface{} {
			v, err := s.storage.GetContractVerification(ctx, address)
			if err != nil || v == nil {
				return nil
			}
			return map[string]interface{}{
				"address":              v.Address.Hex(),
				"isVerified":           v.IsVerified,
				"name":                 v.Name,
				"compilerVersion":      v.CompilerVersion,
				"optimizationEnabled":  v.OptimizationEnabled,
				"optimizationRuns":     v.OptimizationRuns,
				"licenseType":          v.LicenseType,
				"sourceCode":           v.SourceCode,
				"abi":                  v.ABI,
				"constructorArguments": v.ConstructorArguments,
				"matchGrade":           matchGradeValue(v),
			}
		}),
		// Real-time values from RPC.
		"currentBalance": field(func() interface{} {
			if s.rpcProxy == nil {
				return nil
			}
			return fromNode("currentBalance", nil, func(ctx context.Context) interface{} {
				resp, err := s.rpcProxy.GetBalance(ctx, &rpcproxy.BalanceRequest{Address: address})
				if err != nil || resp == nil {
					return nil
				}
				return resp.Balance.String()
			})
		}),
		"nonce": field(func() interface{} {
			if s.rpcProxy == nil {
				return nil
			}
			return fromNode("nonce", nil, func(ctx context.Context) interface{} {
				resp, err := s.rpcProxy.GetNonce(ctx, &rpcproxy.NonceRequest{Address: address})
				if err != nil || resp == nil {
					return nil
				}
				return fmt.Sprintf("%d", resp.Nonce)
			})
		}),
		"isToken": field(func() interface{} { return metadata() != nil }),
		"tokenMetadata": field(func() interface{} {
			if m := metadata(); m != nil {
				return mapTokenMetadata(m)
			}
			return nil
		}),
		// EIP-7702 SetCode information
		"hasDelegation": field(func() interface{} {
			d := delegation()
			return d != nil && d.HasDelegation
		}),
		"delegationTarget": field(func() interface{} {
			if d := delegation(); d != nil && d.DelegationTarget != nil {
				return d.DelegationTarget.Hex()
			}
			return nil
		}),
		"asAuthorityCount": field(func() interface{} {
			if st := setCode(); st != nil {
				return st.AsAuthorityCount
			}
			return 0
		}),
		"asTargetCount": field(func() interface{} {
			if st := setCode(); st != nil {
				return st.AsTargetCount
			}
			return 0
		}),
	}, nil
}

// addressHistory summarizes the transactions indexed for an address: how
// many, in which direction, and the first and last block (0: none).
type addressHistory struct {
	total, sent, received int
	first, last           uint64
}

func (s *Schema) addressHistory(ctx context.Context, address common.Address) addressHistory {
	var h addressHistory
	hashes, _, err := s.storage.GetTransactionsByAddress(ctx, address, port.Page{Limit: 10000, Offset: 0})
	if err != nil {
		return h
	}
	h.total = len(hashes)
	// A hash that cannot be read leaves nil entries, which are skipped.
	txs, locations, _ := s.storage.GetTransactions(ctx, hashes)
	for i, tx := range txs {
		if tx == nil {
			continue
		}
		if location := locations[i]; location != nil {
			if h.first == 0 || location.BlockHeight < h.first {
				h.first = location.BlockHeight
			}
			h.last = max(h.last, location.BlockHeight)
		}
		if tx.To != nil && *tx.To == address {
			h.received++
		}
		if tx.From == address {
			h.sent++
		}
	}
	return h
}

// ========== Contract Creation Resolvers ==========

// resolveContractCreation resolves contract creation information by contract address
func (s *Schema) resolveContractCreation(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	creation, err := addressReader.GetContractCreation(ctx, address)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		return nil, s.resolveFailure("failed to get contract creation", err, zap.String("address", addressStr))
	}

	return s.contractCreationToMapWithName(ctx, creation), nil
}

// resolveContracts resolves all deployed contracts with pagination
func (s *Schema) resolveContracts(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	contracts, next, err := addressReader.ListContracts(ctx, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to list contracts", err)
	}

	// Get total count
	totalCount, err := addressReader.GetContractsCount(ctx)
	if err != nil {
		s.logger.Warn("failed to get contracts count", zap.Error(err))
		totalCount = len(contracts)
	}

	// Convert to maps with contract name from verification data
	nodes := make([]interface{}, 0, len(contracts))
	for _, creation := range contracts {
		nodes = append(nodes, s.contractCreationToMapWithName(ctx, creation))
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": totalCount,
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveContractsByCreator resolves contracts created by a specific address
func (s *Schema) resolveContractsByCreator(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	creatorStr, err := argRequired[string](p.Args, "creator", "invalid creator address")
	if err != nil {
		return nil, err
	}

	creator := argAddressLenient(creatorStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	contracts, next, err := addressReader.GetContractsByCreator(ctx, creator, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get contracts by creator", err, zap.String("creator", creatorStr))
	}

	// Get full contract creation info for each contract
	nodes := make([]interface{}, 0, len(contracts))
	for _, contractAddr := range contracts {
		creation, err := addressReader.GetContractCreation(ctx, contractAddr)
		if err != nil {
			s.logger.Warn("failed to get contract creation details",
				zap.String("contract", contractAddr.Hex()),
				zap.Error(err))
			continue
		}
		nodes = append(nodes, s.contractCreationToMapWithName(ctx, creation))
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// ========== Internal Transaction Resolvers ==========

// resolveInternalTransactions resolves internal transactions for a transaction hash
func (s *Schema) resolveInternalTransactions(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	txHashStr, err := argRequired[string](p.Args, "transactionHash", "invalid transaction hash")
	if err != nil {
		return nil, err
	}

	txHash := argHashLenient(txHashStr)

	if reader, ok := executioncalls.InternalReader(s.storage); ok {
		return s.internalCallNodes(ctx, reader, txHash, txHashStr)
	}

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	internals, err := addressReader.GetInternalTransactions(ctx, txHash)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return []interface{}{}, nil
		}
		return nil, s.resolveFailure("failed to get internal transactions", err, zap.String("txHash", txHashStr))
	}

	nodes := make([]interface{}, len(internals))
	for i, internal := range internals {
		nodes[i] = s.internalTransactionToMap(internal)
	}

	return nodes, nil
}

// internalCallNodes answers internalTransactions from the stored call frames.
func (s *Schema) internalCallNodes(ctx context.Context, reader port.ExecutionCallReader, txHash common.Hash, txHashStr string) (interface{}, error) {
	budget, ok := ctx.Value(callBudgetKey{}).(*callBudget)
	if !ok {
		budget = newCallBudget()
	}
	if !budget.open() {
		return nil, nil
	}
	calls, err := executioncalls.InternalCalls(ctx, s.storage, reader, txHash, budget.take)
	if errors.Is(err, errTooManyInternalCalls) {
		return nil, err
	}
	if err != nil {
		return nil, s.resolveFailure("failed to get internal transactions", err, zap.String("txHash", txHashStr))
	}

	nodes := make([]interface{}, len(calls))
	for i, call := range calls {
		nodes[i] = s.internalCallToMap(call)
	}

	return nodes, nil
}

// resolveInternalTransactionsCollected tells whether the internal transactions
// of a transaction are collected.
func (s *Schema) resolveInternalTransactionsCollected(p graphql.ResolveParams) (interface{}, error) {
	txHashStr, err := argRequired[string](p.Args, "transactionHash", "invalid transaction hash")
	if err != nil {
		return nil, err
	}

	collected, err := executioncalls.InternalCollected(p.Context, s.storage, argHashLenient(txHashStr))
	if err != nil {
		return nil, s.resolveFailure("failed to get internal transactions", err, zap.String("txHash", txHashStr))
	}

	return collected, nil
}

// resolveInternalTransactionsByAddress resolves internal transactions involving a specific address
func (s *Schema) resolveInternalTransactionsByAddress(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	isFrom, err := argRequired[bool](p.Args, "isFrom", "invalid isFrom parameter")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	internals, next, err := addressReader.GetInternalTransactionsByAddress(ctx, address, isFrom, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get internal transactions by address", err, zap.String("address", addressStr), zap.Bool("isFrom", isFrom))
	}

	nodes := make([]interface{}, len(internals))
	for i, internal := range internals {
		nodes[i] = s.internalTransactionToMap(internal)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// ========== ERC20 Transfer Resolvers ==========

// resolveERC20Transfer resolves ERC20 transfer by transaction hash and log index
func (s *Schema) resolveERC20Transfer(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	txHashStr, err := argRequired[string](p.Args, "transactionHash", "invalid transaction hash")
	if err != nil {
		return nil, err
	}

	logIndex, err := argRequired[int](p.Args, "logIndex", "invalid log index")
	if err != nil {
		return nil, err
	}

	txHash := argHashLenient(txHashStr)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	transfer, err := addressReader.GetERC20Transfer(ctx, txHash, uint(logIndex))
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		return nil, s.resolveFailure("failed to get ERC20 transfer", err, zap.String("txHash", txHashStr), zap.Int("logIndex", logIndex))
	}

	return s.erc20TransferToMap(transfer), nil
}

// resolveERC20TransfersByToken resolves ERC20 transfers for a specific token contract
func (s *Schema) resolveERC20TransfersByToken(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	tokenStr, err := argRequired[string](p.Args, "token", "invalid token address")
	if err != nil {
		return nil, err
	}

	token := argAddressLenient(tokenStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	transfers, next, err := addressReader.GetERC20TransfersByToken(ctx, token, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get ERC20 transfers by token", err, zap.String("token", tokenStr))
	}

	nodes := make([]interface{}, len(transfers))
	for i, transfer := range transfers {
		nodes[i] = s.erc20TransferToMap(transfer)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveERC20TransfersByAddress resolves ERC20 transfers involving a specific address
func (s *Schema) resolveERC20TransfersByAddress(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	isFrom, err := argRequired[bool](p.Args, "isFrom", "invalid isFrom parameter")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	transfers, next, err := addressReader.GetERC20TransfersByAddress(ctx, address, isFrom, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get ERC20 transfers by address", err, zap.String("address", addressStr), zap.Bool("isFrom", isFrom))
	}

	nodes := make([]interface{}, len(transfers))
	for i, transfer := range transfers {
		nodes[i] = s.erc20TransferToMap(transfer)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// ========== ERC721 Transfer Resolvers ==========

// resolveERC721Transfer resolves ERC721 transfer by transaction hash and log index
func (s *Schema) resolveERC721Transfer(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	txHashStr, err := argRequired[string](p.Args, "transactionHash", "invalid transaction hash")
	if err != nil {
		return nil, err
	}

	logIndex, err := argRequired[int](p.Args, "logIndex", "invalid log index")
	if err != nil {
		return nil, err
	}

	txHash := argHashLenient(txHashStr)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	transfer, err := addressReader.GetERC721Transfer(ctx, txHash, uint(logIndex))
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		return nil, s.resolveFailure("failed to get ERC721 transfer", err, zap.String("txHash", txHashStr), zap.Int("logIndex", logIndex))
	}

	return s.erc721TransferToMap(transfer), nil
}

// resolveERC721TransfersByToken resolves ERC721 transfers for a specific NFT contract
func (s *Schema) resolveERC721TransfersByToken(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	tokenStr, err := argRequired[string](p.Args, "token", "invalid token address")
	if err != nil {
		return nil, err
	}

	token := argAddressLenient(tokenStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	transfers, next, err := addressReader.GetERC721TransfersByToken(ctx, token, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get ERC721 transfers by token", err, zap.String("token", tokenStr))
	}

	nodes := make([]interface{}, len(transfers))
	for i, transfer := range transfers {
		nodes[i] = s.erc721TransferToMap(transfer)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveERC721TransfersByAddress resolves ERC721 transfers involving a specific address
func (s *Schema) resolveERC721TransfersByAddress(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	addressStr, err := argRequired[string](p.Args, "address", "invalid address")
	if err != nil {
		return nil, err
	}

	isFrom, err := argRequired[bool](p.Args, "isFrom", "invalid isFrom parameter")
	if err != nil {
		return nil, err
	}

	address := argAddressLenient(addressStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	transfers, next, err := addressReader.GetERC721TransfersByAddress(ctx, address, isFrom, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get ERC721 transfers by address", err, zap.String("address", addressStr), zap.Bool("isFrom", isFrom))
	}

	nodes := make([]interface{}, len(transfers))
	for i, transfer := range transfers {
		nodes[i] = s.erc721TransferToMap(transfer)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// resolveERC721Owner resolves current owner of an NFT token
func (s *Schema) resolveERC721Owner(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	tokenStr, err := argRequired[string](p.Args, "token", "invalid token address")
	if err != nil {
		return nil, err
	}

	tokenIdStr, err := argRequired[string](p.Args, "tokenId", "invalid token ID")
	if err != nil {
		return nil, err
	}

	token := argAddressLenient(tokenStr)
	tokenId, err := argBigInt("tokenId", tokenIdStr, "invalid token ID format")
	if err != nil {
		return nil, err
	}

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	owner, err := addressReader.GetERC721Owner(ctx, token, tokenId)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil
		}
		return nil, s.resolveFailure("failed to get ERC721 owner", err, zap.String("token", tokenStr), zap.String("tokenId", tokenIdStr))
	}

	return owner.Hex(), nil
}

// resolveNFTsByOwner resolves all NFTs owned by a specific address
func (s *Schema) resolveNFTsByOwner(p graphql.ResolveParams) (interface{}, error) {
	ctx := p.Context
	ownerStr, err := argRequired[string](p.Args, "owner", "invalid owner address")
	if err != nil {
		return nil, err
	}

	owner := argAddressLenient(ownerStr)

	pagination := parsePaginationParams(p, constants.DefaultMaxPaginationLimit)

	// Check if storage implements AddressIndexReader
	addressReader, ok := s.storage.(port.AddressIndexReader)
	if !ok {
		return nil, fmt.Errorf("storage does not support address indexing")
	}

	nfts, next, err := addressReader.GetNFTsByOwner(ctx, owner, pagination.page())
	if err != nil {
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		return nil, s.resolveFailure("failed to get NFTs by owner", err, zap.String("owner", ownerStr))
	}

	nodes := make([]interface{}, len(nfts))
	for i, nft := range nfts {
		nodes[i] = s.nftOwnershipToMap(nft)
	}

	return map[string]interface{}{
		"nodes":      nodes,
		"totalCount": len(nodes),
		"pageInfo":   cursorPageInfo(pagination, next),
	}, nil
}

// ========== Helper mapper functions ==========

// contractCreationToMapWithName converts ContractCreation to a map with contract name from verification
func (s *Schema) contractCreationToMapWithName(ctx context.Context, creation *port.ContractCreation) map[string]interface{} {
	m := map[string]interface{}{
		"contractAddress": creation.ContractAddress.Hex(),
		"name":            nil,
		"creator":         creation.Creator.Hex(),
		"transactionHash": creation.TransactionHash.Hex(),
		"blockNumber":     fmt.Sprintf("%d", creation.BlockNumber),
		"timestamp":       fmt.Sprintf("%d", creation.Timestamp),
		"bytecodeSize":    creation.BytecodeSize,
	}

	// Try to get contract name from verification data
	verification, err := s.storage.GetContractVerification(ctx, creation.ContractAddress)
	if err == nil && verification != nil && verification.Name != "" {
		m["name"] = verification.Name
	}

	return m
}

// internalTransactionToMap converts InternalTransaction to a map
func (s *Schema) internalTransactionToMap(internal *port.InternalTransaction) map[string]interface{} {
	m := map[string]interface{}{
		"transactionHash": internal.TransactionHash.Hex(),
		"blockNumber":     fmt.Sprintf("%d", internal.BlockNumber),
		"index":           internal.Index,
		"type":            internal.Type,
		"from":            internal.From.Hex(),
		"to":              internal.To.Hex(),
		"value":           internal.Value.String(),
		"gas":             fmt.Sprintf("%d", internal.Gas),
		"gasUsed":         fmt.Sprintf("%d", internal.GasUsed),
		"input":           fmt.Sprintf("0x%x", internal.Input),
		"output":          fmt.Sprintf("0x%x", internal.Output),
		"depth":           internal.Depth,
		"callValue":       internal.Value.String(),
		"target":          internal.To.Hex(),
	}

	if internal.Error != "" {
		m["error"] = internal.Error
	}

	return m
}

// internalCallToMap converts a stored call frame to the InternalTransaction
// type. value and to cannot be null there, so a frame without them answers "0"
// and the zero address, and callValue and target are null.
func (s *Schema) internalCallToMap(call executioncalls.InternalCall) map[string]interface{} {
	internal := call.InternalTransaction
	if internal.Value == nil {
		internal.Value = new(big.Int)
	}
	m := s.internalTransactionToMap(&internal)
	if call.Value == nil {
		m["callValue"] = nil
	}
	if !call.HasTarget {
		m["target"] = nil
	}
	m["reverted"] = call.Reverted
	m["ancestorReverted"] = call.AncestorReverted
	return m
}

// erc20TransferToMap converts ERC20Transfer to a map
func (s *Schema) erc20TransferToMap(transfer *port.ERC20Transfer) map[string]interface{} {
	return map[string]interface{}{
		"contractAddress": transfer.ContractAddress.Hex(),
		"from":            transfer.From.Hex(),
		"to":              transfer.To.Hex(),
		"value":           transfer.Value.String(),
		"transactionHash": transfer.TransactionHash.Hex(),
		"blockNumber":     fmt.Sprintf("%d", transfer.BlockNumber),
		"logIndex":        int(transfer.LogIndex),
		"timestamp":       fmt.Sprintf("%d", transfer.Timestamp),
	}
}

// erc721TransferToMap converts ERC721Transfer to a map
func (s *Schema) erc721TransferToMap(transfer *port.ERC721Transfer) map[string]interface{} {
	return map[string]interface{}{
		"contractAddress": transfer.ContractAddress.Hex(),
		"from":            transfer.From.Hex(),
		"to":              transfer.To.Hex(),
		"tokenId":         transfer.TokenId.String(),
		"transactionHash": transfer.TransactionHash.Hex(),
		"blockNumber":     fmt.Sprintf("%d", transfer.BlockNumber),
		"logIndex":        int(transfer.LogIndex),
		"timestamp":       fmt.Sprintf("%d", transfer.Timestamp),
	}
}

// nftOwnershipToMap converts NFTOwnership to a map
func (s *Schema) nftOwnershipToMap(nft *port.NFTOwnership) map[string]interface{} {
	return map[string]interface{}{
		"contractAddress": nft.ContractAddress.Hex(),
		"tokenId":         nft.TokenId.String(),
		"owner":           nft.Owner.Hex(),
	}
}
