package constants

import "time"

// API Server Constants
const (
	// DefaultAPIHost is the default API server host
	DefaultAPIHost = "localhost"

	// DefaultAPIPort is the default API server port
	DefaultAPIPort = 8080

	// MinPort is the minimum valid port number
	MinPort = 1

	// MaxPort is the maximum valid port number
	MaxPort = 65535

	// DefaultReadTimeout is the default HTTP read timeout
	DefaultReadTimeout = 15 * time.Second

	// DefaultWriteTimeout is the default HTTP write timeout
	DefaultWriteTimeout = 15 * time.Second

	// DefaultIdleTimeout is the default HTTP idle timeout
	DefaultIdleTimeout = 60 * time.Second

	// DefaultShutdownTimeout is the default graceful shutdown timeout
	DefaultShutdownTimeout = 30 * time.Second

	// DefaultMaxHeaderBytes is the default maximum request header size (1 MB)
	DefaultMaxHeaderBytes = 1 << 20 // 1 MB

	// DefaultRateLimitPerSecond is the default rate limit of the API
	// (requests per second per client address)
	DefaultRateLimitPerSecond = 100

	// DefaultRateLimitBurst is the default rate limit burst size
	DefaultRateLimitBurst = 200

	// DefaultJSONRPCMaxFiltersPerClient is the default number of active
	// JSON-RPC filters (eth_newFilter and the like) one client address may
	// hold (api.jsonrpc.max_filters_per_client).
	DefaultJSONRPCMaxFiltersPerClient = 64

	// DefaultSubscriptionMaxCatchUpReads is how many reads of stored events
	// resuming subscriptions run at a time: of a PostgreSQL pool of four
	// connections, one is reserved for API queries and ingestion needs one.
	DefaultSubscriptionMaxCatchUpReads = 2

	// DefaultGraphQLMaxDepth is the default deepest field nesting of a
	// GraphQL request (the introspection query of GraphQL tools is 13 deep)
	DefaultGraphQLMaxDepth = 15

	// DefaultGraphQLMaxComplexity is the default highest complexity of a
	// GraphQL request: about 2x the costliest indexer-frontend query asking
	// for pages of 100
	DefaultGraphQLMaxComplexity = 5000

	// DefaultGraphQLMaxExecutionTime is the default longest execution of a
	// GraphQL query. It is below DefaultWriteTimeout, so that the client can
	// still be answered.
	DefaultGraphQLMaxExecutionTime = 12 * time.Second

	// DefaultJSONRPCMaxExecutionTime is the default longest execution of the
	// calls of one JSON-RPC request. It is below DefaultWriteTimeout for the
	// same reason.
	DefaultJSONRPCMaxExecutionTime = 12 * time.Second

	// DefaultMaxConcurrentStatistics is how many statistic queries of one
	// chain run at once by default. A statistic query reads a block range or
	// the whole chain and holds a database connection meanwhile.
	DefaultMaxConcurrentStatistics = 2

	// StatisticWait is the longest a statistic query waits for a slot.
	StatisticWait = 5 * time.Second

	// StatisticRetryAfter is the delay a refused statistic query is told.
	StatisticRetryAfter = 2 * time.Second

	// GraphQLCodeRetryLater is the extensions.code of a request refused
	// because the server is busy.
	GraphQLCodeRetryLater = "RETRY_LATER"

	// GraphQLCodeQueryTimeout is the extensions.code of a query ended by
	// that limit; the REST API reads it to choose its status.
	GraphQLCodeQueryTimeout = "QUERY_TIMEOUT"

	// DefaultMaxOffset is the default largest list offset the APIs accept
	// (api.max_offset).
	DefaultMaxOffset = 10000
)

// API Paths
const (
	// DefaultGraphQLPath is the default GraphQL endpoint path
	DefaultGraphQLPath = "/graphql"

	// DefaultGraphQLPlaygroundPath is the default GraphQL playground path
	DefaultGraphQLPlaygroundPath = "/playground"

	// DefaultJSONRPCPath is the default JSON-RPC endpoint path
	DefaultJSONRPCPath = "/rpc"

	// DefaultGraphQLSubscriptionPath is the default GraphQL subscription (WebSocket) path
	DefaultGraphQLSubscriptionPath = "/graphql/ws"

	// DefaultRESTPath is the prefix of the REST API
	DefaultRESTPath = "/v1"
)

// Fetcher Constants
const (
	// DefaultNumWorkers is the default number of worker goroutines for concurrent fetching
	DefaultNumWorkers = 100

	// MinWorkers is the minimum number of workers
	MinWorkers = 1

	// MaxWorkers is the maximum number of workers
	MaxWorkers = 1000

	// DefaultBatchSize is the default batch size for fetching blocks
	DefaultBatchSize = 10

	// DefaultMaxRetries is the default maximum number of retries for failed operations
	DefaultMaxRetries = 3

	// DefaultRetryDelay is the default delay between retries
	DefaultRetryDelay = 1 * time.Second

	// DefaultRetryBackoffMultiplier is the default backoff multiplier for exponential backoff
	DefaultRetryBackoffMultiplier = 2

	// Adaptive Optimization Constants
	// DefaultMetricsWindowSize is the size of the sliding window for metrics averaging
	DefaultMetricsWindowSize = 100

	// DefaultOptimizationInterval is how often to adjust fetcher parameters
	DefaultOptimizationInterval = 30 * time.Second

	// DefaultRateLimitWindow is the time window for rate limit detection
	DefaultRateLimitWindow = 5 * time.Minute

	// Large Block Processing Constants
	// LargeBlockThreshold is the gas threshold to consider a block as "large"
	LargeBlockThreshold = 50000000 // 50M gas

	// DefaultReceiptBatchSize is the number of receipts to process per batch for large blocks
	DefaultReceiptBatchSize = 100

	// DefaultMaxReceiptWorkers is the maximum number of workers for parallel receipt processing
	DefaultMaxReceiptWorkers = 10
)

// Storage Constants
const (
	// DefaultCacheSize is the default cache size in MB for PebbleDB
	DefaultCacheSize = 128 // MB

	// DefaultMaxOpenFiles is the default maximum number of open files for PebbleDB
	DefaultMaxOpenFiles = 1000

	// DefaultWriteBuffer is the default write buffer size in MB for PebbleDB
	DefaultWriteBuffer = 64 // MB

	// DefaultCompactionConcurrency is the default number of concurrent compactions
	DefaultCompactionConcurrency = 4
)

// Pagination Constants
const (
	// DefaultPaginationLimit is the default pagination limit
	DefaultPaginationLimit = 10

	// DefaultMaxPaginationLimit is the default maximum pagination limit
	DefaultMaxPaginationLimit = 100

	// MaxPaginationLimitExtended is the extended maximum pagination limit for specific queries
	MaxPaginationLimitExtended = 1000

	// MinPaginationLimit is the minimum pagination limit
	MinPaginationLimit = 1
)

// Query Constants
const (
	// DefaultQueryTimeout is the default timeout for database queries
	DefaultQueryTimeout = 30 * time.Second

	// DefaultLongQueryTimeout is the timeout for long-running queries
	DefaultLongQueryTimeout = 60 * time.Second
)

// WebSocket Constants
const (
	// DefaultWSReadBufferSize is the default WebSocket read buffer size
	DefaultWSReadBufferSize = 1024

	// DefaultWSWriteBufferSize is the default WebSocket write buffer size
	DefaultWSWriteBufferSize = 1024

	// DefaultWSPingInterval is the default WebSocket ping interval
	DefaultWSPingInterval = 30 * time.Second

	// DefaultWSPongTimeout is the default WebSocket pong timeout
	DefaultWSPongTimeout = 60 * time.Second

	// DefaultWSWriteTimeout is the default WebSocket write timeout
	DefaultWSWriteTimeout = 10 * time.Second
)

// EventBus Constants
const (
	// DefaultEventBufferSize is the default event buffer size
	DefaultEventBufferSize = 100

	// DefaultMaxSubscribers is the default maximum number of subscribers
	DefaultMaxSubscribers = 1000

	// DefaultEventTimeout is the default event delivery timeout
	DefaultEventTimeout = 5 * time.Second

	// DefaultPublishBufferSize is the default publish channel buffer size
	DefaultPublishBufferSize = 1000

	// DefaultSubscribeBufferSize is the default subscribe channel buffer size
	DefaultSubscribeBufferSize = 100

	// DefaultEventBusPublishBuffer is the indexer's default publish channel
	// size (eventbus.publish_buffer_size). A 1000-transaction block alone
	// publishes over 2000 events; the buffer is sized so that slow
	// subscribers do not make the bus drop events. Empty slots cost 16 bytes.
	DefaultEventBusPublishBuffer = 65536

	// DefaultEventBusSubscriberBuffer is the default channel size of API
	// subscriptions (eventbus.subscriber_buffer_size).
	DefaultEventBusSubscriberBuffer = 16384

	// DefaultOutboxRetention is how many delivered events stay in the
	// outbox, so consumers can ask for the events they missed.
	DefaultOutboxRetention = 100_000
)

// Size Constants
const (
	// BytesPerKB represents bytes in a kilobyte
	BytesPerKB = 1024

	// BytesPerMB represents bytes in a megabyte
	BytesPerMB = 1024 * BytesPerKB

	// BytesPerGB represents bytes in a gigabyte
	BytesPerGB = 1024 * BytesPerMB
)

// Math Constants
const (
	// PercentageMultiplier is used for converting fractions to percentages
	PercentageMultiplier = 100
)

// Bitmap Constants
const (
	// BitsPerByte is the number of bits in a byte
	BitsPerByte = 8
)

// Gas Constants
const (
	// DefaultGasLimit is a typical gas limit for standard transactions
	DefaultGasLimit = 21000

	// DefaultMaxGasLimit is a typical maximum gas limit per block
	DefaultMaxGasLimit = 30000000

	// LargeBlockGasLimit is the gas limit for very large blocks (Stable-One specific)
	LargeBlockGasLimit = 105000000
)

// Blockchain Constants
const (
	// GenesisBlockNumber is the block number of the genesis block
	GenesisBlockNumber = 0
)

// Note: Chain-specific constants like DefaultEpochLength and
// DefaultConfirmationBlocks are in chain.go

// Retry and Backoff Constants
const (
	// MaxRetryAttempts is the maximum number of retry attempts
	MaxRetryAttempts = 5

	// InitialRetryDelay is the initial delay for exponential backoff
	InitialRetryDelay = 100 * time.Millisecond

	// MaxRetryDelay is the maximum delay for exponential backoff
	MaxRetryDelay = 30 * time.Second
)

// Monitoring Constants
const (
	// DefaultMetricsInterval is the default interval for metrics collection
	DefaultMetricsInterval = 10 * time.Second

	// DefaultHealthCheckInterval is the default health check interval
	DefaultHealthCheckInterval = 30 * time.Second
)

// Quotas of the MCP endpoint (mcp.*). A setting above its Max is refused at
// startup.
const (
	// DefaultMCPCallsPerMinute and MaxMCPCallsPerMinute bound the calls of
	// one API key that reach a backend in a minute.
	DefaultMCPCallsPerMinute = 60
	MaxMCPCallsPerMinute     = 600
	// DefaultMCPConcurrentCalls and MaxMCPConcurrentCalls bound the calls of
	// one API key that run or wait at once.
	DefaultMCPConcurrentCalls = 2
	MaxMCPConcurrentCalls     = 8
	// MaxMCPAnswerBytes is the largest answer of a call, the default too, and
	// MinMCPAnswerBytes the smallest a setting may give: the fixed part of
	// every answer but a dossier fits in it.
	MaxMCPAnswerBytes = 64 << 10
	MinMCPAnswerBytes = 4 << 10
)
