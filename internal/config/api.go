package config

import (
	"fmt"
	"net/netip"
	"time"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/constants"
)

// APIConfig holds API server configuration
type APIConfig struct {
	Enabled       bool   `yaml:"enabled"`
	Host          string `yaml:"host"`
	Port          int    `yaml:"port"`
	EnableGraphQL bool   `yaml:"enable_graphql"`
	EnableJSONRPC bool   `yaml:"enable_jsonrpc"`
	// EnableWebSocket is not used: it served the /ws event hub, which was
	// removed. It stays readable for one release, and true is reported
	// (UnsupportedSettings).
	EnableWebSocket          bool     `yaml:"enable_websocket"`
	EnableWebSocketKeepAlive bool     `yaml:"enable_websocket_keepalive"`
	EnableCORS               bool     `yaml:"enable_cors"`
	AllowedOrigins           []string `yaml:"allowed_origins"`

	// EnableREST serves the REST API of the most polled paths under /v1
	// (/chains/<id>/v1 in multi-chain mode).
	EnableREST bool `yaml:"enable_rest"`

	// TrustedProxies are the reverse proxies (addresses or CIDR ranges)
	// whose X-Forwarded-For and X-Real-IP headers name the client. The
	// headers of any other peer are ignored: clients can write them.
	TrustedProxies []string `yaml:"trusted_proxies"`
	// Keys are the API keys of the operations that need one (the
	// notification API), label -> key; the label names the caller in
	// logs. Without keys those operations refuse every request. A key is
	// sent in the X-API-Key header. Environment: INDEXER_API_KEYS as
	// "label:key,label:key".
	Keys map[string]string `yaml:"keys"`
	// KeyScopes grants scopes to a key's label (label -> scopes; scopes:
	// public_read, agent_read, notify_write, admin_abi, admin_verify,
	// ops_admin). A label without an entry holds notify_write only. The
	// ABI, contract registration and /subscribers operations need
	// admin_abi, admin_abi and ops_admin.
	KeyScopes map[string][]string `yaml:"key_scopes"`
	// EnableKeyAuth makes every request except /health, /version and
	// /metrics need a valid key. It needs Keys.
	EnableKeyAuth bool `yaml:"enable_api_key_auth"`
	// RateLimit limits the requests of each client address.
	RateLimit APIRateLimitConfig `yaml:"rate_limit"`
	// GraphQL bounds what one GraphQL request may ask for.
	GraphQL APIGraphQLConfig `yaml:"graphql"`
	// JSONRPC bounds what one JSON-RPC client may hold.
	JSONRPC APIJSONRPCConfig `yaml:"jsonrpc"`

	// MaxOffset is the largest list offset the APIs accept (GraphQL,
	// JSON-RPC and REST); a request over it is refused before the store is
	// read. Deeper pages are read with the after cursor. It must be
	// positive.
	MaxOffset int `yaml:"max_offset"`
	// MaxConcurrentStatistics is how many statistic queries of one chain,
	// those that read a block range or the whole chain, run at once over
	// GraphQL, REST and JSON-RPC together. 0 means no limit.
	MaxConcurrentStatistics int `yaml:"max_concurrent_statistics"`

	// SubscriptionEngine delivers GraphQL subscriptions through the
	// subscription engine (refactoring plan R3-3): events encoded once per
	// subscription kind, slow connections disconnected with the sequence to
	// resubscribe from. false subscribes each client subscription to the
	// event bus directly, as before.
	SubscriptionEngine bool `yaml:"subscription_engine"`

	// SubscriptionMaxCatchUpReads is how many reads of stored events the
	// subscriptions resuming from a sequence run at a time, of each chain;
	// the others wait their turn. 0 means the default,
	// constants.DefaultSubscriptionMaxCatchUpReads.
	SubscriptionMaxCatchUpReads int `yaml:"subscription_max_catch_up_reads"`
	// MaxSubscriptionConnectionsPerClient is how many subscription WebSocket
	// connections (all chains together) one client address may hold; one
	// over it is answered with 429. The client address is the one
	// api.rate_limit uses. 0 turns the limit off.
	MaxSubscriptionConnectionsPerClient int `yaml:"max_subscription_connections_per_client"`
	// SubscriptionInitTimeout closes a subscription connection that sends no
	// connection_init within it (code 4408). 0 turns it off.
	SubscriptionInitTimeout time.Duration `yaml:"subscription_init_timeout"`
}

// APIRateLimitConfig limits the API requests of each client address.
type APIRateLimitConfig struct {
	Enabled   bool    `yaml:"enabled"`
	PerSecond float64 `yaml:"per_second"`
	Burst     int     `yaml:"burst"`
}

// APIGraphQLConfig bounds GraphQL requests, which are refused before they
// run when over a bound, and GraphQL subscription connections. 0 turns a
// bound off.
type APIGraphQLConfig struct {
	// MaxDepth is the deepest field nesting allowed.
	MaxDepth int `yaml:"max_depth"`
	// MaxComplexity is the highest complexity allowed: every field counts
	// 1, and the fields under a page count once per row asked for.
	MaxComplexity int `yaml:"max_complexity"`
	// MaxExecutionTime is the longest a query operation may execute, the
	// wait for a database connection included. Mutations and subscriptions
	// are not bound by it.
	MaxExecutionTime time.Duration `yaml:"max_execution_time"`
	// MaxSubscriptionConnections is how many subscription WebSocket
	// connections (/graphql/ws, and /chains/{id}/graphql/ws of all chains
	// together) the server holds; one over it is answered with 429.
	MaxSubscriptionConnections int `yaml:"max_subscription_connections"`
	// MaxSubscriptionsPerConnection is how many subscriptions one of those
	// connections may run; one over it gets an error for its id.
	MaxSubscriptionsPerConnection int `yaml:"max_subscriptions_per_connection"`
}

// APIJSONRPCConfig bounds the JSON-RPC state one client address may hold and
// the time of its requests.
type APIJSONRPCConfig struct {
	// MaxFiltersPerClient is how many active filters (eth_newFilter,
	// eth_newBlockFilter, eth_newPendingTransactionFilter) one client
	// address may hold; the client address is the one api.rate_limit uses.
	// It must be positive. A client over it gets -32060 until it uninstalls
	// a filter or one expires (5 minutes without a poll).
	MaxFiltersPerClient int `yaml:"max_filters_per_client"`
	// MaxExecutionTime is the longest the calls of one request may execute,
	// the calls of a batch together. Methods that change data are not bound
	// by it once they have started.
	MaxExecutionTime time.Duration `yaml:"max_execution_time"`
}

// minAPIKeyLength is the shortest API key accepted, so a guessable key
// cannot be configured by mistake.
const minAPIKeyLength = 24

// validate checks the API's security settings.
func (a *APIConfig) validate() error {
	seen := map[string]string{}
	for label, key := range a.Keys {
		if label == "" {
			return fmt.Errorf("api.keys: a key has no label")
		}
		if len(key) < minAPIKeyLength {
			return fmt.Errorf("api.keys: the key of %q is shorter than %d characters", label, minAPIKeyLength)
		}
		if other, dup := seen[key]; dup {
			return fmt.Errorf("api.keys: %q and %q have the same key", other, label)
		}
		seen[key] = label
	}
	if a.EnableKeyAuth && len(a.Keys) == 0 {
		return fmt.Errorf("api.enable_api_key_auth needs api.keys")
	}
	for label, names := range a.KeyScopes {
		if _, ok := a.Keys[label]; !ok {
			return fmt.Errorf("api.key_scopes: %q has no key in api.keys", label)
		}
		if _, err := middleware.ParseScopes(names); err != nil {
			return fmt.Errorf("api.key_scopes: %q: %w", label, err)
		}
	}
	for _, p := range a.TrustedProxies {
		if _, err := netip.ParsePrefix(p); err == nil {
			continue
		}
		if _, err := netip.ParseAddr(p); err != nil {
			return fmt.Errorf("api.trusted_proxies: %q is neither an IP address nor a CIDR range", p)
		}
	}
	if a.RateLimit.Enabled && (a.RateLimit.PerSecond <= 0 || a.RateLimit.Burst <= 0) {
		return fmt.Errorf("api.rate_limit.per_second and burst must be positive (or set api.rate_limit.enabled: false)")
	}
	if a.GraphQL.MaxDepth < 0 || a.GraphQL.MaxComplexity < 0 {
		return fmt.Errorf("api.graphql.max_depth and max_complexity cannot be negative (0 turns a bound off)")
	}
	if a.GraphQL.MaxExecutionTime < 0 {
		return fmt.Errorf("api.graphql.max_execution_time cannot be negative (0 turns the limit off)")
	}
	if a.GraphQL.MaxSubscriptionConnections < 0 || a.GraphQL.MaxSubscriptionsPerConnection < 0 {
		return fmt.Errorf("api.graphql.max_subscription_connections and max_subscriptions_per_connection cannot be negative (0 turns a limit off)")
	}
	if a.SubscriptionMaxCatchUpReads < 0 {
		return fmt.Errorf("api.subscription_max_catch_up_reads cannot be negative (0 means the default, %d)", constants.DefaultSubscriptionMaxCatchUpReads)
	}
	if a.MaxSubscriptionConnectionsPerClient < 0 || a.SubscriptionInitTimeout < 0 {
		return fmt.Errorf("api.max_subscription_connections_per_client and subscription_init_timeout cannot be negative (0 turns them off)")
	}
	if a.JSONRPC.MaxFiltersPerClient <= 0 {
		return fmt.Errorf("api.jsonrpc.max_filters_per_client must be positive")
	}
	if a.JSONRPC.MaxExecutionTime < 0 {
		return fmt.Errorf("api.jsonrpc.max_execution_time cannot be negative (0 turns the limit off)")
	}
	if a.MaxConcurrentStatistics < 0 {
		return fmt.Errorf("api.max_concurrent_statistics cannot be negative (0 turns the limit off)")
	}
	if a.MaxOffset <= 0 {
		return fmt.Errorf("api.max_offset must be positive (got %d); the default is %d", a.MaxOffset, constants.DefaultMaxOffset)
	}
	return nil
}
