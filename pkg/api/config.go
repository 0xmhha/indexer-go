package api

import (
	"errors"
	"fmt"
	"time"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/constants"
)

// Config holds API server configuration
type Config struct {
	// ReserveQueryReader opts a cohosted ingest/API process into one reserved
	// short-read slot inside its existing Store pool (when supported).
	ReserveQueryReader bool
	// Host is the server host (default: localhost)
	Host string

	// Port is the server port (default: 8080)
	Port int

	// ReadTimeout is the maximum duration for reading the entire request
	ReadTimeout time.Duration

	// WriteTimeout is the maximum duration before timing out writes
	WriteTimeout time.Duration

	// IdleTimeout is the maximum duration to wait for the next request
	IdleTimeout time.Duration

	// EnableCORS enables CORS middleware
	EnableCORS bool

	// AllowedOrigins is a list of allowed CORS origins ("*" allows every
	// origin). WebSocket upgrades check their Origin against it too.
	AllowedOrigins []string

	// TrustedProxies are the addresses and CIDR ranges of the reverse
	// proxies whose X-Forwarded-For and X-Real-IP headers name the client.
	// Without them the client is the connection's peer.
	TrustedProxies []string

	// GraphQLMaxDepth and GraphQLMaxComplexity bound GraphQL requests
	// (0: no limit).
	GraphQLMaxDepth      int
	GraphQLMaxComplexity int

	// GraphQLMaxExecutionTime is the longest a GraphQL query executes
	// (0: no limit).
	GraphQLMaxExecutionTime time.Duration

	// JSONRPCMaxExecutionTime is the longest the calls of one JSON-RPC
	// request execute (0: no limit).
	JSONRPCMaxExecutionTime time.Duration

	// MaxConcurrentStatistics is how many statistic queries of one chain
	// run at once, over GraphQL, REST and JSON-RPC together
	// (api.max_concurrent_statistics). 0 means no limit.
	MaxConcurrentStatistics int
	// statisticWait replaces constants.StatisticWait in tests.
	statisticWait time.Duration

	// GraphQLMaxSubscriptionConnections bounds the server's subscription
	// WebSocket connections, those of all chains together, and
	// GraphQLMaxSubscriptionsPerConnection the subscriptions of each
	// (0: no limit).
	GraphQLMaxSubscriptionConnections    int
	GraphQLMaxSubscriptionsPerConnection int

	// SubscriptionMaxCatchUpReads bounds the reads of stored events that
	// resuming subscriptions run at a time, of each chain (0: the default,
	// stream.DefaultMaxCatchUpReads).
	SubscriptionMaxCatchUpReads int
	// MaxSubscriptionConnectionsPerClient bounds the subscription WebSocket
	// connections of one client address, and SubscriptionInitTimeout the
	// wait for their connection_init (0: no bound).
	MaxSubscriptionConnectionsPerClient int
	SubscriptionInitTimeout             time.Duration

	// JSONRPCMaxFiltersPerClient is how many active JSON-RPC filters one
	// client address may hold (must be positive).
	JSONRPCMaxFiltersPerClient int
	// MaxOffset is the largest list offset GraphQL, JSON-RPC and REST
	// accept. 0 means constants.DefaultMaxOffset, so a Config that leaves
	// it out (or a wiring line that drops it) still has the cap; a negative
	// value turns the cap off. The user setting api.max_offset must be
	// positive (internal/config).
	MaxOffset int

	// MaxHeaderBytes is the maximum size of request headers
	MaxHeaderBytes int

	// EnableGraphQL enables GraphQL API
	EnableGraphQL bool

	// EnableJSONRPC enables JSON-RPC API
	EnableJSONRPC bool

	// EnableREST serves the REST API of the most polled paths under
	// RESTPath (default /v1)
	EnableREST bool
	RESTPath   string

	// StreamResume serves the change stream's outbox (eventbus.outbox):
	// the streamSequence query and subscriptions that resume from a
	// sequence (fromSequence).
	StreamResume bool

	// DirectSubscriptions delivers GraphQL subscriptions through a bus
	// subscription each instead of the subscription engine
	// (api.subscription_engine: false).
	DirectSubscriptions bool

	// HealthOnly serves only /health, /version, /metrics and /subscribers:
	// the HTTP server of an indexing process that leaves the API to other
	// processes (node.role ingest, refactoring plan R4-1).
	HealthOnly bool

	// DeclaredOnly serves what an indexer of declared data (indexer.mode:
	// declared) has: the GraphQL extensions and subscriptions, without the
	// explorer's queries, REST, JSON-RPC and Etherscan APIs.
	DeclaredOnly bool

	// EnableWebSocketKeepAlive enables WebSocket keep-alive (ping/pong)
	// When enabled, server sends ping every 54 seconds with 60 second timeout
	// Default: false
	EnableWebSocketKeepAlive bool

	// GraphQLPath is the GraphQL endpoint path (default: /graphql)
	GraphQLPath string

	// GraphQLPlaygroundPath is the GraphQL playground path (default: /playground)
	GraphQLPlaygroundPath string

	// JSONRPCPath is the JSON-RPC endpoint path (default: /rpc). Its /v1 and
	// /v2 are the paths of the protocol versions; a trailing slash is dropped.
	JSONRPCPath string

	// ShutdownTimeout is the graceful shutdown timeout
	ShutdownTimeout time.Duration

	// EnableRateLimit enables rate limiting middleware
	EnableRateLimit bool

	// RateLimitPerSecond is the number of requests allowed per second per
	// client address
	RateLimitPerSecond float64

	// RateLimitBurst is the maximum burst size
	RateLimitBurst int

	// EnableAPIKeyAuth enables API key authentication middleware
	// When enabled, all API endpoints (except health/metrics/version) require a valid API key
	// Default: false (disabled for development)
	EnableAPIKeyAuth bool

	// APIKeys maps valid API keys to their labels (for logging/identification)
	// Example: {"sk-abc123": "frontend-app", "sk-def456": "admin-dashboard"}
	APIKeys map[string]string

	// KeyScopes maps a key's label to its scope names (api.key_scopes). A
	// label without an entry holds notify_write only. The scope names are
	// those of internal/api/middleware (ParseScope).
	KeyScopes map[string][]string
}

// DefaultConfig returns a default API server configuration
func DefaultConfig() *Config {
	return &Config{
		Host:                       constants.DefaultAPIHost,
		Port:                       constants.DefaultAPIPort,
		ReadTimeout:                constants.DefaultReadTimeout,
		WriteTimeout:               constants.DefaultWriteTimeout,
		IdleTimeout:                constants.DefaultIdleTimeout,
		EnableCORS:                 true,
		AllowedOrigins:             []string{"*"},
		MaxHeaderBytes:             constants.DefaultMaxHeaderBytes,
		EnableGraphQL:              true,
		EnableJSONRPC:              true,
		EnableREST:                 true,
		RESTPath:                   constants.DefaultRESTPath,
		EnableWebSocketKeepAlive:   false, // Disabled by default
		GraphQLPath:                constants.DefaultGraphQLPath,
		GraphQLPlaygroundPath:      constants.DefaultGraphQLPlaygroundPath,
		JSONRPCPath:                constants.DefaultJSONRPCPath,
		ShutdownTimeout:            constants.DefaultShutdownTimeout,
		EnableRateLimit:            true,
		RateLimitPerSecond:         constants.DefaultRateLimitPerSecond,
		RateLimitBurst:             constants.DefaultRateLimitBurst,
		GraphQLMaxDepth:            constants.DefaultGraphQLMaxDepth,
		GraphQLMaxComplexity:       constants.DefaultGraphQLMaxComplexity,
		GraphQLMaxExecutionTime:    constants.DefaultGraphQLMaxExecutionTime,
		JSONRPCMaxExecutionTime:    constants.DefaultJSONRPCMaxExecutionTime,
		MaxConcurrentStatistics:    constants.DefaultMaxConcurrentStatistics,
		MaxOffset:                  constants.DefaultMaxOffset,
		JSONRPCMaxFiltersPerClient: constants.DefaultJSONRPCMaxFiltersPerClient,
		EnableAPIKeyAuth:           false, // Disabled by default for development
	}
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if c.Host == "" {
		return errors.New("host cannot be empty")
	}
	if c.Port < constants.MinPort || c.Port > constants.MaxPort {
		return fmt.Errorf("port must be between %d and %d", constants.MinPort, constants.MaxPort)
	}
	if c.ReadTimeout <= 0 {
		return errors.New("read timeout must be positive")
	}
	if c.WriteTimeout <= 0 {
		return errors.New("write timeout must be positive")
	}
	if c.IdleTimeout <= 0 {
		return errors.New("idle timeout must be positive")
	}
	if c.MaxHeaderBytes <= 0 {
		return errors.New("max header bytes must be positive")
	}
	if c.ShutdownTimeout <= 0 {
		return errors.New("shutdown timeout must be positive")
	}

	// At least one API must be enabled, except for a server that serves
	// only health and metrics.
	if !c.HealthOnly && !c.EnableGraphQL && !c.EnableJSONRPC && !c.EnableREST {
		return errors.New("at least one API (GraphQL, JSON-RPC or REST) must be enabled")
	}

	if c.EnableRateLimit && (c.RateLimitPerSecond <= 0 || c.RateLimitBurst <= 0) {
		return errors.New("rate limit per second and burst must be positive when rate limiting is enabled")
	}
	if c.GraphQLMaxDepth < 0 || c.GraphQLMaxComplexity < 0 {
		return errors.New("GraphQL depth and complexity limits cannot be negative")
	}
	if c.GraphQLMaxExecutionTime < 0 {
		return errors.New("GraphQL execution time limit cannot be negative")
	}
	if c.JSONRPCMaxExecutionTime < 0 {
		return errors.New("JSON-RPC execution time limit cannot be negative")
	}
	if c.MaxConcurrentStatistics < 0 {
		return errors.New("the limit of concurrent statistic queries cannot be negative")
	}
	if c.GraphQLMaxSubscriptionConnections < 0 || c.GraphQLMaxSubscriptionsPerConnection < 0 {
		return errors.New("GraphQL subscription limits cannot be negative")
	}
	if c.SubscriptionMaxCatchUpReads < 0 || c.MaxSubscriptionConnectionsPerClient < 0 || c.SubscriptionInitTimeout < 0 {
		return errors.New("subscription catch-up reads, connections per client and init timeout cannot be negative")
	}
	if c.JSONRPCMaxFiltersPerClient <= 0 {
		return errors.New("JSON-RPC max filters per client must be positive")
	}
	if c.servesJSONRPC() {
		if err := c.checkJSONRPCPath(); err != nil {
			return err
		}
	}
	if _, err := apimiddleware.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return err
	}

	// Validate API key auth configuration
	if c.EnableAPIKeyAuth && len(c.APIKeys) == 0 {
		return errors.New("API key auth is enabled but no API keys are configured")
	}
	if _, err := c.keyScopes(); err != nil {
		return err
	}

	return nil
}

// Address returns the server address in host:port format
func (c *Config) Address() string {
	return c.Host + ":" + fmt.Sprintf("%d", c.Port)
}

// keyScopes parses KeyScopes into the middleware's scope type.
func (c *Config) keyScopes() (map[string][]apimiddleware.Scope, error) {
	out := make(map[string][]apimiddleware.Scope, len(c.KeyScopes))
	for label, names := range c.KeyScopes {
		scopes, err := apimiddleware.ParseScopes(names)
		if err != nil {
			return nil, fmt.Errorf("key scopes of %q: %w", label, err)
		}
		out[label] = scopes
	}
	return out, nil
}

// statisticGate returns a new gate for the statistic queries of one chain,
// nil without a limit.
func (c *Config) statisticGate() *apimiddleware.StatisticGate {
	wait := c.statisticWait
	if wait == 0 {
		wait = constants.StatisticWait
	}
	return apimiddleware.NewStatisticGate(c.MaxConcurrentStatistics, wait)
}

// maxOffset returns the offset cap the servers enforce: MaxOffset, the
// default when it is 0, or 0 (no cap, as the handlers read it) when it is
// negative.
func (c *Config) maxOffset() int {
	switch {
	case c.MaxOffset == 0:
		return constants.DefaultMaxOffset
	case c.MaxOffset < 0:
		return 0
	default:
		return c.MaxOffset
	}
}
