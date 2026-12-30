package config

import (
	"os"
	"time"

	"github.com/0xmhha/indexer-go/internal/constants"
)

// SetDefaults sets default values for the configuration
func (c *Config) SetDefaults() {
	c.Operations = c.Operations.WithDefaults()
	// RPC defaults
	if c.Indexer.PollInterval == 0 {
		c.Indexer.PollInterval = 50 * time.Millisecond
	}
	if c.RPC.Timeout == 0 {
		c.RPC.Timeout = constants.DefaultQueryTimeout
	}

	// Log defaults
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.Format == "" {
		c.Log.Format = "json"
	}

	// Indexer defaults
	if c.Indexer.StateBatchSize == 0 {
		c.Indexer.StateBatchSize = 1
	}
	if c.Indexer.StateWorkers == 0 {
		c.Indexer.StateWorkers = 4
	}
	if c.Indexer.StateMaxBytes == 0 {
		c.Indexer.StateMaxBytes = 16 << 20
	}
	if c.Indexer.Workers == 0 {
		c.Indexer.Workers = constants.DefaultNumWorkers
	}
	if c.Indexer.ChunkSize == 0 {
		c.Indexer.ChunkSize = constants.DefaultMaxPaginationLimit
	}

	// API defaults
	if c.API.Host == "" {
		c.API.Host = constants.DefaultAPIHost
	}
	if c.API.Port == 0 {
		c.API.Port = constants.DefaultAPIPort
	}
	if c.API.AllowedOrigins == nil {
		c.API.AllowedOrigins = []string{"*"}
	}

	c.MCP.setDefaults()

	// MultiChain defaults
	if c.MultiChain.HealthCheckInterval == 0 {
		c.MultiChain.HealthCheckInterval = 30 * time.Second
	}
	if c.MultiChain.MaxUnhealthyDuration == 0 {
		c.MultiChain.MaxUnhealthyDuration = 5 * time.Minute
	}
	if c.MultiChain.AutoRestartDelay == 0 {
		c.MultiChain.AutoRestartDelay = 30 * time.Second
	}

	// Notifications defaults
	if c.Notifications.Webhook.Timeout == 0 {
		c.Notifications.Webhook.Timeout = 10 * time.Second
	}
	if c.Notifications.Webhook.MaxRetries == 0 {
		c.Notifications.Webhook.MaxRetries = 3
	}
	if c.Notifications.Webhook.MaxConcurrent == 0 {
		c.Notifications.Webhook.MaxConcurrent = 10
	}
	if c.Notifications.Webhook.SignatureHeader == "" {
		c.Notifications.Webhook.SignatureHeader = "X-Signature-256"
	}
	if c.Notifications.Email.SMTPPort == 0 {
		c.Notifications.Email.SMTPPort = 587
	}
	if c.Notifications.Email.MaxRecipients == 0 {
		c.Notifications.Email.MaxRecipients = 10
	}
	if c.Notifications.Email.RateLimitPerMinute == 0 {
		c.Notifications.Email.RateLimitPerMinute = 60
	}
	if c.Notifications.Slack.Timeout == 0 {
		c.Notifications.Slack.Timeout = 10 * time.Second
	}
	if c.Notifications.Slack.MaxRetries == 0 {
		c.Notifications.Slack.MaxRetries = 3
	}
	if c.Notifications.Slack.DefaultUsername == "" {
		c.Notifications.Slack.DefaultUsername = "Indexer Bot"
	}
	if c.Notifications.Slack.DefaultIconEmoji == "" {
		c.Notifications.Slack.DefaultIconEmoji = ":robot_face:"
	}
	if c.Notifications.Slack.RateLimitPerMinute == 0 {
		c.Notifications.Slack.RateLimitPerMinute = 30
	}
	if c.Notifications.Retry.InitialDelay == 0 {
		c.Notifications.Retry.InitialDelay = time.Second
	}
	if c.Notifications.Retry.MaxDelay == 0 {
		c.Notifications.Retry.MaxDelay = 5 * time.Minute
	}
	if c.Notifications.Retry.Multiplier == 0 {
		c.Notifications.Retry.Multiplier = 2.0
	}
	if c.Notifications.Retry.MaxAttempts == 0 {
		c.Notifications.Retry.MaxAttempts = 5
	}
	if c.Notifications.Queue.BufferSize == 0 {
		c.Notifications.Queue.BufferSize = 1000
	}
	if c.Notifications.Queue.Workers == 0 {
		c.Notifications.Queue.Workers = 5
	}
	if c.Notifications.Queue.BatchSize == 0 {
		c.Notifications.Queue.BatchSize = 50
	}
	if c.Notifications.Queue.FlushInterval == 0 {
		c.Notifications.Queue.FlushInterval = time.Second
	}
	if c.Notifications.Storage.HistoryRetention == 0 {
		c.Notifications.Storage.HistoryRetention = 7 * 24 * time.Hour
	}
	if c.Notifications.Storage.MaxSettingsPerUser == 0 {
		c.Notifications.Storage.MaxSettingsPerUser = 100
	}
	if c.Notifications.Storage.MaxPendingNotifications == 0 {
		c.Notifications.Storage.MaxPendingNotifications = 10000
	}

	// EventBus defaults
	if c.EventBus.Type == "" {
		c.EventBus.Type = "local"
	}
	if c.EventBus.PublishBufferSize == 0 {
		c.EventBus.PublishBufferSize = constants.DefaultEventBusPublishBuffer
	}
	if c.EventBus.SubscriberBufferSize == 0 {
		c.EventBus.SubscriberBufferSize = constants.DefaultEventBusSubscriberBuffer
	}
	if c.EventBus.HistorySize == 0 {
		c.EventBus.HistorySize = 100
	}

	// Node defaults
	if c.Node.ID == "" {
		hostname, err := os.Hostname()
		if err == nil {
			c.Node.ID = hostname
		} else {
			c.Node.ID = "node-1"
		}
	}
	if c.Node.Role == "" {
		c.Node.Role = "all"
	}
	if c.Node.Priority == 0 {
		c.Node.Priority = 1
	}

	// Verifier defaults
	if c.Verifier.SolcBinDir == "" {
		c.Verifier.SolcBinDir = "./solc-bin"
	}
	if c.Verifier.SolcCacheDir == "" {
		c.Verifier.SolcCacheDir = "./solc-cache"
	}
	if c.Verifier.MaxCompilationTime == 0 {
		c.Verifier.MaxCompilationTime = 30 // 30 seconds
	}
	// AllowMetadataVariance defaults to true for compatibility
	// (can be explicitly set to false in config)
}
