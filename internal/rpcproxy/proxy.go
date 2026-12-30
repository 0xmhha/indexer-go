package rpcproxy

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"

	abidata "github.com/0xmhha/indexer-go/internal/abi"
	"github.com/0xmhha/indexer-go/internal/publicerror"
)

// Proxy is the main RPC proxy service
type Proxy struct {
	config         *Config
	logger         *zap.Logger
	ethClient      *ethclient.Client
	rpcClient      *rpc.Client
	storage        port.ContractVerificationReader
	cache          *Cache
	keyBuilder     *CacheKeyBuilder
	circuitBreaker *CircuitBreaker
	rateLimiter    *rate.Limiter
	flight         singleflight.Group // one node request per key at a time
	ipLimiters     sync.Map           // map[string]*rate.Limiter
	mu             sync.RWMutex
	started        bool
	latencySum     int64
	latencyCount   int64

	// Requests to the node: running now, answered and not answered.
	nodeActive    atomic.Int64
	nodeSucceeded atomic.Int64
	nodeFailed    atomic.Int64
}

// NewProxy creates a new RPC proxy service
func NewProxy(
	ethClient *ethclient.Client,
	rpcClient *rpc.Client,
	storage port.ContractVerificationReader,
	config *Config,
	logger *zap.Logger,
) *Proxy {
	if config == nil {
		config = DefaultConfig()
	}

	if logger == nil {
		logger = zap.NewNop()
	}

	p := &Proxy{
		config:         config,
		logger:         logger,
		ethClient:      ethClient,
		rpcClient:      rpcClient,
		storage:        storage,
		cache:          NewCache(config.Cache),
		keyBuilder:     NewCacheKeyBuilder("rpcproxy"),
		circuitBreaker: NewCircuitBreaker(config.CircuitBreaker),
		rateLimiter:    rate.NewLimiter(rate.Limit(config.RateLimit.RequestsPerSecond), config.RateLimit.BurstSize),
	}

	return p
}

// Start starts the proxy service
func (p *Proxy) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.started {
		return nil
	}

	p.started = true

	p.logger.Info("RPC Proxy service started")
	return nil
}

// Stop gracefully stops the proxy service
func (p *Proxy) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.started {
		p.cache.Close() // its cleanup runs from NewProxy on
		return nil
	}

	p.cache.Close()
	p.started = false

	p.logger.Info("RPC Proxy service stopped")
	return nil
}

// ContractCall executes a contract call and returns decoded result
func (p *Proxy) ContractCall(ctx context.Context, req *ContractCallRequest) (*ContractCallResponse, error) {
	// Build cache key. A call without an ABI does not name the stored one:
	// after the stored ABI changes, an answer lives until its TTL ends.
	blockStr := "latest"
	if req.BlockNumber != nil {
		blockStr = req.BlockNumber.String()
	}
	cacheKey := p.keyBuilder.ContractCall(req.ContractAddress.Hex(), req.MethodName, string(req.Params), blockStr, req.ABI)

	v, err := p.load(ctx, cacheKey, nil, func(ctx context.Context) (interface{}, time.Duration, error) {
		// Get ABI
		var call *abidata.Call
		var err error

		if req.ABI != "" {
			// Use provided ABI
			call, err = abidata.FindCall(req.ABI, req.MethodName)
			if err != nil && !errors.Is(err, abidata.ErrNoMethod) {
				return nil, 0, fmt.Errorf("failed to parse provided ABI: %w", publicerror.Input(err))
			}
		} else {
			// Get ABI from storage
			verification, err := p.storage.GetContractVerification(ctx, req.ContractAddress)
			if err != nil {
				return nil, 0, ErrContractNotVerified
			}
			if verification.ABI == "" {
				return nil, 0, ErrABINotFound
			}
			call, err = abidata.FindCall(verification.ABI, req.MethodName)
			if err != nil && !errors.Is(err, abidata.ErrNoMethod) {
				return nil, 0, fmt.Errorf("failed to parse stored ABI: %w", err)
			}
		}

		if errors.Is(err, abidata.ErrNoMethod) {
			return nil, 0, ErrMethodNotFound
		}

		// Parse parameters
		var params []interface{}
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &params); err != nil {
				return nil, 0, fmt.Errorf("failed to parse parameters: %w", publicerror.Input(err))
			}
		}

		// Convert params to correct types based on ABI
		convertedParams, err := p.convertParams(call.Inputs, params)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to convert parameters: %w", publicerror.Input(err))
		}

		// Pack the call data
		callData, err := packCall(call, convertedParams)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to pack call data: %w", publicerror.Input(err))
		}

		// Create call message
		msg := ethereum.CallMsg{
			To:   &req.ContractAddress,
			Data: callData,
		}

		// Execute call
		start := time.Now()
		var result []byte
		err = p.askNode(func() (err error) {
			result, err = p.ethClient.CallContract(ctx, msg, req.BlockNumber)
			return err
		})
		latency := time.Since(start)

		p.recordLatency(latency)

		if err != nil {
			p.circuitBreaker.RecordFailure()
			return nil, 0, fmt.Errorf("contract call failed: %w", PublicError(err))
		}

		p.circuitBreaker.RecordSuccess()

		// Unpack result
		var decoded interface{}
		decodedOk := false

		if len(call.Outputs) > 0 {
			outputs, err := call.Unpack(result)
			if err == nil && len(outputs) > 0 {
				if len(outputs) == 1 {
					decoded = p.formatOutput(outputs[0])
				} else {
					formattedOutputs := make([]interface{}, len(outputs))
					for i, out := range outputs {
						formattedOutputs[i] = p.formatOutput(out)
					}
					decoded = formattedOutputs
				}
				decodedOk = true
			}
		}

		response := &ContractCallResponse{
			Result:    decoded,
			RawResult: fmt.Sprintf("0x%x", result),
			Decoded:   decodedOk,
		}

		// Determine cache TTL based on method name
		ttl := p.config.Cache.DefaultTTL
		methodLower := strings.ToLower(req.MethodName)
		if methodLower == "name" || methodLower == "symbol" || methodLower == "decimals" {
			ttl = p.config.Cache.TokenMetadataTTL
		} else if strings.Contains(methodLower, "balance") {
			ttl = p.config.Cache.BalanceTTL
		}
		return response, ttl, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*ContractCallResponse), nil
}

// GetTransactionStatus returns the current status of a transaction
func (p *Proxy) GetTransactionStatus(ctx context.Context, txHash common.Hash) (*TransactionStatusResponse, error) {
	// Cached pending statuses are not served: a pending transaction is
	// asked again (callers waiting together still share one request).
	cacheKey := p.keyBuilder.TransactionStatus(txHash.Hex())
	settled := func(v interface{}) bool {
		resp, ok := v.(*TransactionStatusResponse)
		return ok && resp.Status != TxStatusPending
	}
	// unanswered is a later call of the lookup that failed. The status is
	// still given, and the request counts by this error.
	var unanswered error
	lookup := func(ctx context.Context) (interface{}, time.Duration, error) {
		start := time.Now()

		// Get transaction
		tx, isPending, err := p.ethClient.TransactionByHash(ctx, txHash)
		if errors.Is(err, ethereum.NotFound) {
			// The node answered: an unknown transaction is no node failure.
			p.circuitBreaker.RecordSuccess()
			return &TransactionStatusResponse{TxHash: txHash, Status: TxStatusNotFound}, 0, nil
		}
		if err != nil {
			p.circuitBreaker.RecordFailure()
			return nil, 0, fmt.Errorf("failed to get transaction: %w", PublicError(err))
		}

		p.circuitBreaker.RecordSuccess()
		_ = tx // Used for future extensions

		if isPending {
			p.recordLatency(time.Since(start))
			// Short cache for pending
			return &TransactionStatusResponse{TxHash: txHash, Status: TxStatusPending}, 5 * time.Second, nil
		}

		// Get receipt for confirmed transaction
		receipt, err := p.ethClient.TransactionReceipt(ctx, txHash)
		if err != nil {
			// Transaction exists but receipt not yet available
			unanswered = err
			p.recordLatency(time.Since(start))
			return &TransactionStatusResponse{TxHash: txHash, Status: TxStatusPending}, 5 * time.Second, nil
		}

		// Get current block for confirmations
		currentBlock, err := p.ethClient.BlockNumber(ctx)
		if err != nil {
			currentBlock, unanswered = 0, err
		}

		blockNum := receipt.BlockNumber.Uint64()
		confirmations := uint64(0)
		if currentBlock >= blockNum {
			confirmations = currentBlock - blockNum + 1
		}

		status := TxStatusSuccess
		if receipt.Status == 0 {
			status = TxStatusFailed
		}

		// Consider confirmed after 12 blocks
		if confirmations >= 12 {
			status = TxStatusConfirmed
		}

		gasUsed := receipt.GasUsed
		blockHash := receipt.BlockHash

		response := &TransactionStatusResponse{
			TxHash:        txHash,
			Status:        status,
			BlockNumber:   &blockNum,
			BlockHash:     &blockHash,
			Confirmations: confirmations,
			GasUsed:       &gasUsed,
		}

		// Cache confirmed transactions longer
		ttl := p.config.Cache.DefaultTTL
		if status == TxStatusConfirmed || status == TxStatusFailed {
			ttl = p.config.Cache.ImmutableTTL
		}
		p.recordLatency(time.Since(start))
		return response, ttl, nil
	}
	v, err := p.load(ctx, cacheKey, settled, func(ctx context.Context) (v interface{}, ttl time.Duration, err error) {
		_ = p.askNode(func() error {
			v, ttl, err = lookup(ctx)
			return cmp.Or(err, unanswered)
		})
		return v, ttl, err
	})
	if err != nil {
		return nil, err
	}
	return v.(*TransactionStatusResponse), nil
}

// GetBalance returns the balance of an address at a specific block from the chain RPC
func (p *Proxy) GetBalance(ctx context.Context, req *BalanceRequest) (*BalanceResponse, error) {
	// Build cache key
	blockStr := "latest"
	if req.BlockNumber != nil {
		blockStr = req.BlockNumber.String()
	}
	cacheKey := p.keyBuilder.Balance(req.Address.Hex(), blockStr)

	v, err := p.load(ctx, cacheKey, nil, func(ctx context.Context) (interface{}, time.Duration, error) {
		start := time.Now()

		var value *big.Int
		err := p.askNode(func() (err error) {
			value, err = p.ethClient.BalanceAt(ctx, req.Address, req.BlockNumber)
			return err
		})
		if err != nil {
			p.circuitBreaker.RecordFailure()
			return nil, 0, fmt.Errorf("failed to get balance: %w", PublicError(err))
		}

		p.circuitBreaker.RecordSuccess()
		p.recordLatency(time.Since(start))

		return &BalanceResponse{
			Address:     req.Address,
			Balance:     value,
			BlockNumber: p.responseBlock(ctx, req.BlockNumber),
		}, p.config.Cache.BalanceTTL, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*BalanceResponse), nil
}

// GetNonce returns the nonce (transaction count) of an address at a specific block
func (p *Proxy) GetNonce(ctx context.Context, req *NonceRequest) (*NonceResponse, error) {
	// Build cache key
	blockStr := "latest"
	if req.BlockNumber != nil {
		blockStr = req.BlockNumber.String()
	}
	cacheKey := p.keyBuilder.Nonce(req.Address.Hex(), blockStr)

	v, err := p.load(ctx, cacheKey, nil, func(ctx context.Context) (interface{}, time.Duration, error) {
		start := time.Now()

		var value uint64
		err := p.askNode(func() (err error) {
			value, err = p.ethClient.NonceAt(ctx, req.Address, req.BlockNumber)
			return err
		})
		if err != nil {
			p.circuitBreaker.RecordFailure()
			return nil, 0, fmt.Errorf("failed to get nonce: %w", PublicError(err))
		}

		p.circuitBreaker.RecordSuccess()
		p.recordLatency(time.Since(start))

		return &NonceResponse{
			Address:     req.Address,
			Nonce:       value,
			BlockNumber: p.responseBlock(ctx, req.BlockNumber),
		}, p.config.Cache.BalanceTTL, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*NonceResponse), nil
}

// GetCode returns the bytecode at an address to check if it's a contract
func (p *Proxy) GetCode(ctx context.Context, req *CodeRequest) (*CodeResponse, error) {
	// Build cache key
	blockStr := "latest"
	if req.BlockNumber != nil {
		blockStr = req.BlockNumber.String()
	}
	cacheKey := p.keyBuilder.Code(req.Address.Hex(), blockStr)

	v, err := p.load(ctx, cacheKey, nil, func(ctx context.Context) (interface{}, time.Duration, error) {
		start := time.Now()

		var value []byte
		err := p.askNode(func() (err error) {
			value, err = p.ethClient.CodeAt(ctx, req.Address, req.BlockNumber)
			return err
		})
		if err != nil {
			p.circuitBreaker.RecordFailure()
			return nil, 0, fmt.Errorf("failed to get code: %w", PublicError(err))
		}

		p.circuitBreaker.RecordSuccess()
		p.recordLatency(time.Since(start))

		return &CodeResponse{
			Address:     req.Address,
			Code:        value,
			IsContract:  len(value) > 0,
			BlockNumber: p.responseBlock(ctx, req.BlockNumber),
		}, p.config.Cache.ImmutableTTL, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*CodeResponse), nil
}

// callAnswer is a cached eth_call answer: the returned data, or the error
// the node answered with (a revert).
type callAnswer struct {
	data []byte
	err  error
}

// Call runs eth_call of msg at block (nil: latest) through the cache, the
// node rate limit and the circuit breaker. An error the node answers (a
// revert, such as a call to a method the contract lacks) is cached like
// data, so it is not asked again until the entry expires; it counts as a
// working node for the circuit breaker. Answers at latest are kept for
// Cache.DefaultTTL, answers at a block for Cache.ImmutableTTL.
func (p *Proxy) Call(ctx context.Context, msg ethereum.CallMsg, block *big.Int) ([]byte, error) {
	if msg.To == nil {
		return nil, errors.New("rpcproxy: a call needs a contract address")
	}
	blockStr := "latest"
	ttl := p.config.Cache.DefaultTTL
	if block != nil {
		blockStr = block.String()
		ttl = p.config.Cache.ImmutableTTL
	}
	cacheKey := p.keyBuilder.EthCall(msg.To.Hex(), msg.Data, blockStr)

	v, err := p.load(ctx, cacheKey, nil, func(ctx context.Context) (interface{}, time.Duration, error) {
		start := time.Now()
		var data []byte
		err := p.askNode(func() (err error) {
			data, err = p.ethClient.CallContract(ctx, msg, block)
			return err
		})
		p.recordLatency(time.Since(start))
		if err != nil {
			var answered rpc.Error
			if !errors.As(err, &answered) {
				p.circuitBreaker.RecordFailure()
				return nil, 0, fmt.Errorf("contract call failed: %w", PublicError(err))
			}
			p.circuitBreaker.RecordSuccess()
			return &callAnswer{err: err}, ttl, nil
		}
		p.circuitBreaker.RecordSuccess()
		return &callAnswer{data: data}, ttl, nil
	})
	if err != nil {
		return nil, err
	}
	a := v.(*callAnswer)
	return a.data, a.err
}

// GetInternalTransactions returns internal transactions for a tx hash
func (p *Proxy) GetInternalTransactions(ctx context.Context, txHash common.Hash) (*InternalTransactionResponse, error) {
	// Internal transactions are immutable once confirmed
	cacheKey := p.keyBuilder.InternalTransactions(txHash.Hex())
	v, err := p.load(ctx, cacheKey, nil, func(ctx context.Context) (interface{}, time.Duration, error) {
		start := time.Now()

		// Use debug_traceTransaction to get internal transactions
		var traceResult map[string]interface{}
		err := p.askNode(func() error {
			return p.rpcClient.CallContext(ctx, &traceResult, "debug_traceTransaction", txHash, map[string]interface{}{
				"tracer": "callTracer",
			})
		})

		p.recordLatency(time.Since(start))

		if err != nil {
			p.circuitBreaker.RecordFailure()
			return nil, 0, fmt.Errorf("failed to trace transaction: %w", PublicError(err))
		}

		p.circuitBreaker.RecordSuccess()

		// Parse trace result
		internalTxs := p.parseTraceResult(traceResult, []int{})

		return &InternalTransactionResponse{
			TxHash:               txHash,
			InternalTransactions: internalTxs,
			TotalCount:           len(internalTxs),
		}, p.config.Cache.ImmutableTTL, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*InternalTransactionResponse), nil
}

// loadTimeout bounds a node request shared by several callers: it runs
// apart from the context of the caller that started it.
const loadTimeout = 30 * time.Second

// load returns the value cached under key or, on a miss, fetches it from
// the node once for every caller asking for the same key at the same time.
// Only a fetch counts against the node rate limit and the circuit breaker;
// a cache hit does not. usable reports whether a cached value may be
// served (nil: any). A fetch returning a TTL of 0 is not cached. A caller
// whose context ends stops waiting; the fetch goes on for the others.
func (p *Proxy) load(ctx context.Context, key string, usable func(interface{}) bool, fetch func(context.Context) (interface{}, time.Duration, error)) (interface{}, error) {
	if v, ok := p.cache.Get(key); ok && (usable == nil || usable(v)) {
		return v, nil
	}
	ch := p.flight.DoChan(key, func() (interface{}, error) {
		// Filled while this caller was not yet in the flight.
		if v, ok := p.cache.Get(key); ok && (usable == nil || usable(v)) {
			return v, nil
		}
		if !p.rateLimiter.Allow() {
			return nil, ErrRateLimited
		}
		if !p.circuitBreaker.Allow() {
			return nil, ErrCircuitOpen
		}
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loadTimeout)
		defer cancel()
		v, ttl, err := p.guard(fctx, fetch)
		if err != nil {
			return nil, err
		}
		if ttl > 0 {
			p.cache.Set(key, v, ttl)
		}
		return v, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.Val, r.Err
	}
}

// errFetchFailed answers a fetch that panicked; the log has the cause.
var errFetchFailed = errors.New("internal error")

// guard runs fetch and turns a panic into an error. The flight runs fetch
// outside the goroutines of the requests, whose recovery does not reach it.
func (p *Proxy) guard(ctx context.Context, fetch func(context.Context) (interface{}, time.Duration, error)) (v interface{}, ttl time.Duration, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			p.logger.Error("reading from the node panicked", zap.Any("panic", cause), zap.Stack("stack"))
			v, ttl, err = nil, 0, errFetchFailed
		}
	}()
	return fetch(ctx)
}

// latestBlockTTL is how long responses reuse the node's latest block
// number. The number is read apart from the value it labels, so it was
// never exact; reusing it bounds the extra node requests of cache misses
// to one per second.
const latestBlockTTL = time.Second

// responseBlock is the block number an account response reports: the
// requested block, or the node's latest (0 when it cannot be read), read
// at most once per latestBlockTTL by all callers together. The read is
// counted as a node request; it belongs to a lookup already admitted, so it
// takes no rate limit token and does not report to the circuit breaker.
func (p *Proxy) responseBlock(ctx context.Context, requested *big.Int) uint64 {
	if requested != nil {
		return requested.Uint64()
	}
	key := p.keyBuilder.prefix + ":blocknumber"
	if v, ok := p.cache.Get(key); ok {
		return v.(uint64)
	}
	v, err, _ := p.flight.Do(key, func() (interface{}, error) {
		if v, ok := p.cache.Get(key); ok {
			return v, nil
		}
		// A panic is an error for every caller sharing this read, as in load.
		v, _, err := p.guard(ctx, func(ctx context.Context) (interface{}, time.Duration, error) {
			var current uint64
			err := p.askNode(func() (err error) {
				current, err = p.ethClient.BlockNumber(ctx)
				return err
			})
			return current, latestBlockTTL, err
		})
		if err != nil {
			return nil, err
		}
		p.cache.Set(key, v, latestBlockTTL)
		return v, nil
	})
	if err != nil {
		return 0
	}
	return v.(uint64)
}

// parseTraceResult parses the callTracer result into internal transactions
func (p *Proxy) parseTraceResult(trace map[string]interface{}, traceAddr []int) []InternalTransaction {
	var result []InternalTransaction

	txType, _ := trace["type"].(string)
	from, _ := trace["from"].(string)
	to, _ := trace["to"].(string)
	valueStr, _ := trace["value"].(string)
	gasStr, _ := trace["gas"].(string)
	gasUsedStr, _ := trace["gasUsed"].(string)
	input, _ := trace["input"].(string)
	output, _ := trace["output"].(string)
	errorMsg, _ := trace["error"].(string)

	value := new(big.Int)
	if valueStr != "" {
		if _, ok := value.SetString(strings.TrimPrefix(valueStr, "0x"), 16); !ok {
			p.logger.Warn("failed to parse trace value", zap.String("value", valueStr))
		}
	}

	gas := uint64(0)
	if gasStr != "" {
		if n, err := fmt.Sscanf(strings.TrimPrefix(gasStr, "0x"), "%x", &gas); n == 0 || err != nil {
			p.logger.Warn("failed to parse trace gas", zap.String("gas", gasStr), zap.Error(err))
		}
	}

	gasUsed := uint64(0)
	if gasUsedStr != "" {
		if n, err := fmt.Sscanf(strings.TrimPrefix(gasUsedStr, "0x"), "%x", &gasUsed); n == 0 || err != nil {
			p.logger.Warn("failed to parse trace gasUsed", zap.String("gasUsed", gasUsedStr), zap.Error(err))
		}
	}

	// Add current call
	internalTx := InternalTransaction{
		Type:         txType,
		From:         common.HexToAddress(from),
		To:           common.HexToAddress(to),
		Value:        value,
		Gas:          gas,
		GasUsed:      gasUsed,
		Input:        input,
		Output:       output,
		Error:        errorMsg,
		Depth:        len(traceAddr),
		TraceAddress: append([]int{}, traceAddr...),
	}
	result = append(result, internalTx)

	// Process nested calls
	if calls, ok := trace["calls"].([]interface{}); ok {
		for i, call := range calls {
			if callMap, ok := call.(map[string]interface{}); ok {
				nestedAddr := append(traceAddr, i)
				nestedTxs := p.parseTraceResult(callMap, nestedAddr)
				result = append(result, nestedTxs...)
			}
		}
	}

	return result
}

// errParamsDoNotFit answers parameters the ABI cannot encode.
var errParamsDoNotFit = errors.New("the parameters do not fit the ABI")

// packCall encodes a call. The abi package expects values of the ABI's Go
// types and panics on some others; the parameters come from the request, so
// that is an error of the request.
func packCall(call *abidata.Call, params []interface{}) (data []byte, err error) {
	defer func() {
		if recover() != nil {
			data, err = nil, errParamsDoNotFit
		}
	}()
	return call.Pack(params)
}

// convertParams converts JSON params to ABI-compatible types
func (p *Proxy) convertParams(inputs []abidata.Param, params []interface{}) ([]interface{}, error) {
	if len(params) != len(inputs) {
		return nil, fmt.Errorf("parameter count mismatch: expected %d, got %d", len(inputs), len(params))
	}

	result := make([]interface{}, len(params))
	for i, input := range inputs {
		converted, err := p.convertParam(input.Type.Leaf, params[i])
		if err != nil {
			return nil, fmt.Errorf("failed to convert parameter %d (%s): %w", i, input.Name, err)
		}
		result[i] = converted
	}

	return result, nil
}

// convertParam converts a single parameter to ABI-compatible type
func (p *Proxy) convertParam(abiType abi.Type, value interface{}) (interface{}, error) {
	switch abiType.T {
	case abi.AddressTy:
		str, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("expected string for address type")
		}
		return common.HexToAddress(str), nil

	case abi.UintTy, abi.IntTy:
		switch v := value.(type) {
		case string:
			n := new(big.Int)
			if strings.HasPrefix(v, "0x") {
				n.SetString(v[2:], 16)
			} else {
				n.SetString(v, 10)
			}
			return n, nil
		case float64:
			return big.NewInt(int64(v)), nil
		case int:
			return big.NewInt(int64(v)), nil
		default:
			return nil, fmt.Errorf("cannot convert %T to uint/int", value)
		}

	case abi.BoolTy:
		b, ok := value.(bool)
		if !ok {
			return nil, fmt.Errorf("expected bool type")
		}
		return b, nil

	case abi.StringTy:
		str, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("expected string type")
		}
		return str, nil

	case abi.BytesTy, abi.FixedBytesTy:
		str, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("expected string for bytes type")
		}
		return common.FromHex(str), nil

	default:
		return value, nil
	}
}

// formatOutput formats ABI output for JSON serialization
func (p *Proxy) formatOutput(value interface{}) interface{} {
	switch v := value.(type) {
	case *big.Int:
		return v.String()
	case common.Address:
		return v.Hex()
	case []byte:
		return fmt.Sprintf("0x%x", v)
	case [32]byte:
		return fmt.Sprintf("0x%x", v[:])
	default:
		return v
	}
}

// askNode runs one request to the node and counts it for GetMetrics. A node
// that answers, with data, "not found" or an error of its own (a revert),
// succeeded; one that does not (connection, timeout, HTTP status, unreadable
// answer) failed.
func (p *Proxy) askNode(request func() error) error {
	p.nodeActive.Add(1)
	answered := false // stays false when request panics
	defer func() {
		p.nodeActive.Add(-1)
		if answered {
			p.nodeSucceeded.Add(1)
		} else {
			p.nodeFailed.Add(1)
		}
	}()
	err := request()
	var own rpc.Error
	answered = err == nil || errors.Is(err, ethereum.NotFound) || errors.As(err, &own)
	return err
}

// recordLatency records request latency for metrics
func (p *Proxy) recordLatency(latency time.Duration) {
	atomic.AddInt64(&p.latencySum, int64(latency))
	atomic.AddInt64(&p.latencyCount, 1)
}

// GetMetrics returns current proxy metrics
func (p *Proxy) GetMetrics() *Metrics {
	success, failed := p.nodeSucceeded.Load(), p.nodeFailed.Load()
	hits, misses, _, _ := p.cache.Stats()

	avgLatency := time.Duration(0)
	count := atomic.LoadInt64(&p.latencyCount)
	if count > 0 {
		avgLatency = time.Duration(atomic.LoadInt64(&p.latencySum) / count)
	}

	return &Metrics{
		TotalRequests:      success + failed,
		SuccessfulRequests: success,
		FailedRequests:     failed,
		CacheHits:          hits,
		CacheMisses:        misses,
		AverageLatency:     avgLatency,
		ActiveWorkers:      int(p.nodeActive.Load()),
		CircuitState:       p.circuitBreaker.State().String(),
	}
}

// GetIPRateLimiter returns or creates a rate limiter for an IP
func (p *Proxy) GetIPRateLimiter(ip string) *rate.Limiter {
	if limiter, ok := p.ipLimiters.Load(ip); ok {
		if rl, ok := limiter.(*rate.Limiter); ok {
			return rl
		}
	}

	limiter := rate.NewLimiter(rate.Limit(p.config.RateLimit.PerIPRequestsPerSecond), p.config.RateLimit.BurstSize/10)
	p.ipLimiters.Store(ip, limiter)
	return limiter
}

// AllowIP checks if a request from an IP should be allowed
func (p *Proxy) AllowIP(ip string) bool {
	if !p.config.RateLimit.PerIPLimit {
		return true
	}
	return p.GetIPRateLimiter(ip).Allow()
}
