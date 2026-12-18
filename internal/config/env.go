package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// LoadFromEnv loads configuration from environment variables
// Environment variables take precedence over file configuration
func (c *Config) LoadFromEnv() error {
	// RPC configuration
	if endpoint := os.Getenv("INDEXER_RPC_ENDPOINT"); endpoint != "" {
		c.RPC.Endpoint = endpoint
	}
	if v := os.Getenv("INDEXER_FINALITY"); v != "" {
		c.Indexer.Finality = v
	}
	if v := os.Getenv("INDEXER_MODE"); v != "" {
		c.Indexer.Mode = v
	}
	if v := os.Getenv("INDEXER_CONFIRMATIONS"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_CONFIRMATIONS: %w", err)
		}
		c.Indexer.Confirmations = n
	}
	if v := os.Getenv("INDEXER_ORPHAN_RETENTION"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_ORPHAN_RETENTION: %w", err)
		}
		c.Indexer.OrphanRetention = n
	}
	if v := os.Getenv("INDEXER_EVENTBUS_OUTBOX"); v != "" {
		on, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_EVENTBUS_OUTBOX: %w", err)
		}
		c.EventBus.Outbox = on
	}
	if v := os.Getenv("INDEXER_EVENTBUS_OUTBOX_RETENTION"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_EVENTBUS_OUTBOX_RETENTION: %w", err)
		}
		c.EventBus.OutboxRetention = n
	}
	if v := os.Getenv("INDEXER_POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_POLL_INTERVAL: %w", err)
		}
		c.Indexer.PollInterval = d
	}
	if v := os.Getenv("INDEXER_RPC_FALLBACK_ENDPOINTS"); v != "" {
		c.RPC.FallbackEndpoints = splitList(v)
	}
	if v := os.Getenv("INDEXER_RPC_RATE_LIMIT"); v != "" {
		r, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_RPC_RATE_LIMIT: %w", err)
		}
		c.RPC.RateLimit = r
	}
	if v := os.Getenv("INDEXER_RPC_WS_ENDPOINT"); v != "" {
		c.RPC.WSEndpoint = v
	}
	if v := os.Getenv("INDEXER_RPC_RECORD_DIR"); v != "" {
		c.RPC.RecordDir = v
	}
	if v := os.Getenv("INDEXER_SOURCE_ERA_DIR"); v != "" {
		c.Source.EraDir = v
	}
	if timeout := os.Getenv("INDEXER_RPC_TIMEOUT"); timeout != "" {
		duration, err := time.ParseDuration(timeout)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_RPC_TIMEOUT: %w", err)
		}
		c.RPC.Timeout = duration
	}

	// Database configuration
	if path := os.Getenv("INDEXER_DB_PATH"); path != "" {
		c.Database.Path = path
	}
	if readonly := os.Getenv("INDEXER_DB_READONLY"); readonly != "" {
		val, err := strconv.ParseBool(readonly)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_DB_READONLY: %w", err)
		}
		c.Database.ReadOnly = val
	}
	if driver := os.Getenv("INDEXER_DB_DRIVER"); driver != "" {
		c.Database.Driver = driver
	}
	if dsn := os.Getenv("INDEXER_DB_POSTGRES_DSN"); dsn != "" {
		c.Database.Postgres.DSN = dsn
	}
	if schema := os.Getenv("INDEXER_DB_POSTGRES_SCHEMA"); schema != "" {
		c.Database.Postgres.Schema = schema
	}
	if cache := os.Getenv("INDEXER_DB_CACHE_MB"); cache != "" {
		val, err := strconv.Atoi(cache)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_DB_CACHE_MB: %w", err)
		}
		c.Database.CacheMB = val
	}
	if conns := os.Getenv("INDEXER_DB_POSTGRES_MAX_CONNS"); conns != "" {
		val, err := strconv.ParseInt(conns, 10, 32)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_DB_POSTGRES_MAX_CONNS: %w", err)
		}
		c.Database.Postgres.MaxConns = int32(val)
	}

	// Log configuration
	if level := os.Getenv("INDEXER_LOG_LEVEL"); level != "" {
		c.Log.Level = level
	}
	if format := os.Getenv("INDEXER_LOG_FORMAT"); format != "" {
		c.Log.Format = format
	}

	// Indexer configuration
	if workers := os.Getenv("INDEXER_WORKERS"); workers != "" {
		val, err := strconv.Atoi(workers)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_WORKERS: %w", err)
		}
		c.Indexer.Workers = val
	}
	if chunkSize := os.Getenv("INDEXER_CHUNK_SIZE"); chunkSize != "" {
		val, err := strconv.Atoi(chunkSize)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_CHUNK_SIZE: %w", err)
		}
		c.Indexer.ChunkSize = val
	}
	if startHeight := os.Getenv("INDEXER_START_HEIGHT"); startHeight != "" {
		val, err := strconv.ParseUint(startHeight, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_START_HEIGHT: %w", err)
		}
		c.Indexer.StartHeight = val
	}
	if atomic := os.Getenv("INDEXER_ATOMIC_BLOCK"); atomic != "" {
		val, err := strconv.ParseBool(atomic)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_ATOMIC_BLOCK: %w", err)
		}
		c.Indexer.AtomicBlock = &val
	}
	if v := os.Getenv("INDEXER_PROFILE_SOURCE"); v != "" {
		val, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_PROFILE_SOURCE: %w", err)
		}
		c.Indexer.ProfileSource = &val
	}
	// INDEXER_FEATURES=name1,-name2 turns name1 on and name2 off.
	if v := os.Getenv("INDEXER_FEATURES"); v != "" {
		if c.Features == nil {
			c.Features = map[string]FeatureConfig{}
		}
		for _, item := range strings.Split(v, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			on := !strings.HasPrefix(item, "-")
			name := strings.TrimPrefix(item, "-")
			fc := c.Features[name] // keeps the section's settings
			fc.Enabled = &on
			c.Features[name] = fc
		}
	}

	// API configuration
	if enabled := os.Getenv("INDEXER_API_ENABLED"); enabled != "" {
		val, err := strconv.ParseBool(enabled)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_ENABLED: %w", err)
		}
		c.API.Enabled = val
	}
	if host := os.Getenv("INDEXER_API_HOST"); host != "" {
		c.API.Host = host
	}
	if port := os.Getenv("INDEXER_API_PORT"); port != "" {
		val, err := strconv.Atoi(port)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_PORT: %w", err)
		}
		c.API.Port = val
	}
	if enableGraphQL := os.Getenv("INDEXER_API_GRAPHQL"); enableGraphQL != "" {
		val, err := strconv.ParseBool(enableGraphQL)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_GRAPHQL: %w", err)
		}
		c.API.EnableGraphQL = val
	}
	if enableJSONRPC := os.Getenv("INDEXER_API_JSONRPC"); enableJSONRPC != "" {
		val, err := strconv.ParseBool(enableJSONRPC)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_JSONRPC: %w", err)
		}
		c.API.EnableJSONRPC = val
	}
	if enableWebSocket := os.Getenv("INDEXER_API_WEBSOCKET"); enableWebSocket != "" {
		val, err := strconv.ParseBool(enableWebSocket)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_WEBSOCKET: %w", err)
		}
		c.API.EnableWebSocket = val
	}
	if enableWebSocketKeepAlive := os.Getenv("INDEXER_API_WEBSOCKET_KEEPALIVE"); enableWebSocketKeepAlive != "" {
		val, err := strconv.ParseBool(enableWebSocketKeepAlive)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_WEBSOCKET_KEEPALIVE: %w", err)
		}
		c.API.EnableWebSocketKeepAlive = val
	}
	if v := os.Getenv("INDEXER_API_REST"); v != "" {
		val, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_REST: %w", err)
		}
		c.API.EnableREST = val
	}
	if v := os.Getenv("INDEXER_API_SUBSCRIPTION_ENGINE"); v != "" {
		val, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_SUBSCRIPTION_ENGINE: %w", err)
		}
		c.API.SubscriptionEngine = val
	}
	if enableCORS := os.Getenv("INDEXER_API_CORS_ENABLED"); enableCORS != "" {
		val, err := strconv.ParseBool(enableCORS)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_CORS_ENABLED: %w", err)
		}
		c.API.EnableCORS = val
	}
	if allowedOrigins := os.Getenv("INDEXER_API_CORS_ALLOWED_ORIGINS"); allowedOrigins != "" {
		origins := make([]string, 0)
		for _, origin := range strings.Split(allowedOrigins, ",") {
			origin = strings.TrimSpace(origin)
			if origin != "" {
				origins = append(origins, origin)
			}
		}
		if len(origins) == 0 {
			origins = []string{"*"}
		}
		c.API.AllowedOrigins = origins
	}
	if v := os.Getenv("INDEXER_API_KEYS"); v != "" {
		keys := map[string]string{}
		for _, entry := range strings.Split(v, ",") {
			if entry = strings.TrimSpace(entry); entry == "" {
				continue
			}
			label, key, ok := strings.Cut(entry, ":")
			if !ok {
				return fmt.Errorf("invalid INDEXER_API_KEYS: entries are label:key")
			}
			keys[strings.TrimSpace(label)] = strings.TrimSpace(key)
		}
		c.API.Keys = keys
	}
	if v := os.Getenv("INDEXER_API_TRUSTED_PROXIES"); v != "" {
		var proxies []string
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				proxies = append(proxies, p)
			}
		}
		c.API.TrustedProxies = proxies
	}
	if v := os.Getenv("INDEXER_API_RATE_LIMIT_ENABLED"); v != "" {
		val, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_RATE_LIMIT_ENABLED: %w", err)
		}
		c.API.RateLimit.Enabled = val
	}
	if v := os.Getenv("INDEXER_API_RATE_LIMIT_PER_SECOND"); v != "" {
		val, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_RATE_LIMIT_PER_SECOND: %w", err)
		}
		c.API.RateLimit.PerSecond = val
	}
	if v := os.Getenv("INDEXER_API_RATE_LIMIT_BURST"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_RATE_LIMIT_BURST: %w", err)
		}
		c.API.RateLimit.Burst = val
	}
	if v := os.Getenv("INDEXER_API_GRAPHQL_MAX_DEPTH"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_GRAPHQL_MAX_DEPTH: %w", err)
		}
		c.API.GraphQL.MaxDepth = val
	}
	if v := os.Getenv("INDEXER_API_GRAPHQL_MAX_COMPLEXITY"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_GRAPHQL_MAX_COMPLEXITY: %w", err)
		}
		c.API.GraphQL.MaxComplexity = val
	}
	if v := os.Getenv("INDEXER_API_JSONRPC_MAX_FILTERS_PER_CLIENT"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_JSONRPC_MAX_FILTERS_PER_CLIENT: %w", err)
		}
		c.API.JSONRPC.MaxFiltersPerClient = val
	}
	if v := os.Getenv("INDEXER_API_MAX_OFFSET"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_API_MAX_OFFSET: %w", err)
		}
		c.API.MaxOffset = val
	}

	// System contracts configuration
	if enabled := os.Getenv("INDEXER_SYSTEM_CONTRACTS_ENABLED"); enabled != "" {
		val, err := strconv.ParseBool(enabled)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_SYSTEM_CONTRACTS_ENABLED: %w", err)
		}
		c.SystemContracts.Enabled = val
	}
	if sourcePath := os.Getenv("INDEXER_SYSTEM_CONTRACTS_SOURCE_PATH"); sourcePath != "" {
		c.SystemContracts.SourcePath = sourcePath
	}
	if includeAbstracts := os.Getenv("INDEXER_SYSTEM_CONTRACTS_INCLUDE_ABSTRACTS"); includeAbstracts != "" {
		val, err := strconv.ParseBool(includeAbstracts)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_SYSTEM_CONTRACTS_INCLUDE_ABSTRACTS: %w", err)
		}
		c.SystemContracts.IncludeAbstracts = val
	}

	// Notifications configuration
	if enabled := os.Getenv("INDEXER_NOTIFICATIONS_ENABLED"); enabled != "" {
		val, err := strconv.ParseBool(enabled)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_NOTIFICATIONS_ENABLED: %w", err)
		}
		c.Notifications.Enabled = val
	}
	if webhookEnabled := os.Getenv("INDEXER_NOTIFICATIONS_WEBHOOK_ENABLED"); webhookEnabled != "" {
		val, err := strconv.ParseBool(webhookEnabled)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_NOTIFICATIONS_WEBHOOK_ENABLED: %w", err)
		}
		c.Notifications.Webhook.Enabled = val
	}
	if emailEnabled := os.Getenv("INDEXER_NOTIFICATIONS_EMAIL_ENABLED"); emailEnabled != "" {
		val, err := strconv.ParseBool(emailEnabled)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_NOTIFICATIONS_EMAIL_ENABLED: %w", err)
		}
		c.Notifications.Email.Enabled = val
	}
	if smtpHost := os.Getenv("INDEXER_NOTIFICATIONS_SMTP_HOST"); smtpHost != "" {
		c.Notifications.Email.SMTPHost = smtpHost
	}
	if smtpPort := os.Getenv("INDEXER_NOTIFICATIONS_SMTP_PORT"); smtpPort != "" {
		val, err := strconv.Atoi(smtpPort)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_NOTIFICATIONS_SMTP_PORT: %w", err)
		}
		c.Notifications.Email.SMTPPort = val
	}
	if smtpUser := os.Getenv("INDEXER_NOTIFICATIONS_SMTP_USERNAME"); smtpUser != "" {
		c.Notifications.Email.SMTPUsername = smtpUser
	}
	if smtpPass := os.Getenv("INDEXER_NOTIFICATIONS_SMTP_PASSWORD"); smtpPass != "" {
		c.Notifications.Email.SMTPPassword = smtpPass
	}
	if fromAddr := os.Getenv("INDEXER_NOTIFICATIONS_EMAIL_FROM"); fromAddr != "" {
		c.Notifications.Email.FromAddress = fromAddr
	}
	if slackEnabled := os.Getenv("INDEXER_NOTIFICATIONS_SLACK_ENABLED"); slackEnabled != "" {
		val, err := strconv.ParseBool(slackEnabled)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_NOTIFICATIONS_SLACK_ENABLED: %w", err)
		}
		c.Notifications.Slack.Enabled = val
	}

	// EventBus configuration
	if ebType := os.Getenv("INDEXER_EVENTBUS_TYPE"); ebType != "" {
		c.EventBus.Type = ebType
	}
	if bufferSize := os.Getenv("INDEXER_EVENTBUS_PUBLISH_BUFFER_SIZE"); bufferSize != "" {
		val, err := strconv.Atoi(bufferSize)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_EVENTBUS_PUBLISH_BUFFER_SIZE: %w", err)
		}
		c.EventBus.PublishBufferSize = val
	}
	if v := os.Getenv("INDEXER_EVENTBUS_SUBSCRIBER_BUFFER_SIZE"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_EVENTBUS_SUBSCRIBER_BUFFER_SIZE: %w", err)
		}
		c.EventBus.SubscriberBufferSize = val
	}
	if historySize := os.Getenv("INDEXER_EVENTBUS_HISTORY_SIZE"); historySize != "" {
		val, err := strconv.Atoi(historySize)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_EVENTBUS_HISTORY_SIZE: %w", err)
		}
		c.EventBus.HistorySize = val
	}
	c.legacyEventBusEnv = legacyEventBusEnv()

	// Node configuration
	if nodeID := os.Getenv("INDEXER_NODE_ID"); nodeID != "" {
		c.Node.ID = nodeID
	}
	if nodeRole := os.Getenv("INDEXER_NODE_ROLE"); nodeRole != "" {
		c.Node.Role = nodeRole
	}
	if nodePriority := os.Getenv("INDEXER_NODE_PRIORITY"); nodePriority != "" {
		val, err := strconv.Atoi(nodePriority)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_NODE_PRIORITY: %w", err)
		}
		c.Node.Priority = val
	}

	return nil
}

// splitList splits a comma-separated value, dropping empty items and
// surrounding spaces.
func splitList(v string) []string {
	var out []string
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
