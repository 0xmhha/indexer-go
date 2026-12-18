package config

import (
	"time"
)

// NotificationsConfig holds notification service configuration
type NotificationsConfig struct {
	// Enabled indicates whether the notification service is active
	Enabled bool `yaml:"enabled"`
	// OperatorLabels are the labels (api.keys) whose keys see and manage
	// every notification setting, including those created before settings
	// had owners; other keys see only the settings they created.
	OperatorLabels []string `yaml:"operator_labels"`
	// MaxSettingsPerOwner caps the settings of one non-operator key (0: no
	// limit; default 100).
	MaxSettingsPerOwner int `yaml:"max_settings_per_owner"`
	// MaxStreamsPerOwner caps the connections one key holds to the
	// notification stream (/v1/subscriptions/stream); default 4.
	MaxStreamsPerOwner int `yaml:"max_streams_per_owner"`
	// DestinationRateLimit caps webhook deliveries per host and Slack
	// deliveries per URL, per second (default 10; 0 for no cap);
	// DestinationBurst is how many may go at once (default 20).
	DestinationRateLimit float64 `yaml:"destination_rate_limit"`
	DestinationBurst     int     `yaml:"destination_burst"`
	// AllowPrivateDestinations lets webhook and Slack deliveries reach
	// loopback, private and other internal addresses. Destinations are
	// chosen by whoever registers a setting, so they are refused by
	// default (server-side request forgery). For development only.
	AllowPrivateDestinations bool `yaml:"allow_private_destinations"`
	// Webhook holds webhook-specific configuration
	Webhook WebhookNotificationConfig `yaml:"webhook"`
	// Email holds email-specific configuration
	Email EmailNotificationConfig `yaml:"email"`
	// Slack holds Slack-specific configuration
	Slack SlackNotificationConfig `yaml:"slack"`
	// Retry holds retry behavior configuration
	Retry RetryNotificationConfig `yaml:"retry"`
	// Queue holds notification queue configuration
	Queue QueueNotificationConfig `yaml:"queue"`
	// Storage holds notification storage configuration
	Storage StorageNotificationConfig `yaml:"storage"`
}

// WebhookNotificationConfig holds webhook notification settings
type WebhookNotificationConfig struct {
	// Enabled determines if webhook notifications are available
	Enabled bool `yaml:"enabled"`
	// Timeout for webhook HTTP requests
	Timeout time.Duration `yaml:"timeout"`
	// MaxRetries is the maximum number of retry attempts
	MaxRetries int `yaml:"max_retries"`
	// MaxConcurrent is the maximum concurrent webhook deliveries
	MaxConcurrent int `yaml:"max_concurrent"`
	// AllowedHosts restricts webhook URLs to specific hosts (empty = allow all)
	AllowedHosts []string `yaml:"allowed_hosts"`
	// SignatureHeader is the header name for HMAC signature
	SignatureHeader string `yaml:"signature_header"`
	// VerifyDestinations accepts a webhook URL only when it echoes a
	// challenge at registration (default false)
	VerifyDestinations bool `yaml:"verify_destinations"`
}

// EmailNotificationConfig holds email notification settings
type EmailNotificationConfig struct {
	// Enabled determines if email notifications are available
	Enabled bool `yaml:"enabled"`
	// SMTPHost is the SMTP server hostname
	SMTPHost string `yaml:"smtp_host"`
	// SMTPPort is the SMTP server port
	SMTPPort int `yaml:"smtp_port"`
	// SMTPUsername for authentication
	SMTPUsername string `yaml:"smtp_username"`
	// SMTPPassword for authentication
	SMTPPassword string `yaml:"smtp_password"`
	// FromAddress is the sender email address
	FromAddress string `yaml:"from_address"`
	// FromName is the sender display name
	FromName string `yaml:"from_name"`
	// UseTLS enables TLS for SMTP connection
	UseTLS bool `yaml:"use_tls"`
	// MaxRecipients per email
	MaxRecipients int `yaml:"max_recipients"`
	// RateLimitPerMinute limits emails per minute
	RateLimitPerMinute int `yaml:"rate_limit_per_minute"`
}

// SlackNotificationConfig holds Slack notification settings
type SlackNotificationConfig struct {
	// Enabled determines if Slack notifications are available
	Enabled bool `yaml:"enabled"`
	// Timeout for Slack API requests
	Timeout time.Duration `yaml:"timeout"`
	// MaxRetries is the maximum number of retry attempts
	MaxRetries int `yaml:"max_retries"`
	// DefaultUsername is the default bot username
	DefaultUsername string `yaml:"default_username"`
	// DefaultIconEmoji is the default bot icon
	DefaultIconEmoji string `yaml:"default_icon_emoji"`
	// RateLimitPerMinute limits Slack messages per minute
	RateLimitPerMinute int `yaml:"rate_limit_per_minute"`
}

// RetryNotificationConfig holds retry behavior configuration
type RetryNotificationConfig struct {
	// InitialDelay is the initial delay before first retry
	InitialDelay time.Duration `yaml:"initial_delay"`
	// MaxDelay is the maximum delay between retries
	MaxDelay time.Duration `yaml:"max_delay"`
	// Multiplier for exponential backoff
	Multiplier float64 `yaml:"multiplier"`
	// MaxAttempts is the maximum total attempts (including initial)
	MaxAttempts int `yaml:"max_attempts"`
}

// QueueNotificationConfig holds notification queue configuration
type QueueNotificationConfig struct {
	// BufferSize is the size of the notification queue buffer
	BufferSize int `yaml:"buffer_size"`
	// Workers is the number of concurrent delivery workers
	Workers int `yaml:"workers"`
	// BatchSize is the maximum batch size for processing
	BatchSize int `yaml:"batch_size"`
	// FlushInterval is how often to flush pending notifications
	FlushInterval time.Duration `yaml:"flush_interval"`
}

// StorageNotificationConfig holds notification storage configuration
type StorageNotificationConfig struct {
	// HistoryRetention is how long to keep delivery history
	HistoryRetention time.Duration `yaml:"history_retention"`
	// MaxSettingsPerUser limits notification settings per user
	MaxSettingsPerUser int `yaml:"max_settings_per_user"`
	// MaxPendingNotifications limits pending notifications
	MaxPendingNotifications int `yaml:"max_pending_notifications"`
}
