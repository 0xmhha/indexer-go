package config

import (
	"os"
	"sort"
	"strings"
)

// EventBusConfig holds EventBus configuration for distributed operations
type EventBusConfig struct {
	// Type is the event bus type. Only "local" is wired; "redis", "kafka" and
	// "hybrid" pass validation but are ignored and reported by
	// UnsupportedSettings.
	Type string `yaml:"type"`
	// PublishBufferSize is the size of the publish buffer
	PublishBufferSize int `yaml:"publish_buffer_size"`
	// SubscriberBufferSize is the channel size of each API subscription
	// (GraphQL subscriptions). Events are dropped for
	// a subscriber only when its channel is full.
	SubscriberBufferSize int `yaml:"subscriber_buffer_size"`
	// HistorySize is the number of events to keep in history for replay
	HistorySize int `yaml:"history_size"`
	// Outbox records the events of indexed blocks in the block's storage
	// transaction and delivers them through a relay in sequence order
	// (default). false publishes them directly after the commit, the
	// earlier behaviour, without sequence numbers.
	Outbox bool `yaml:"outbox"`
	// OutboxRetention is how many delivered events the outbox keeps in the
	// database after the relay delivered them; 0 keeps all.
	OutboxRetention uint64 `yaml:"outbox_retention"`
	// Redis and Kafka hold the sections of the removed Redis and Kafka event
	// buses. Config files that still carry them keep loading; the content is
	// discarded and UnsupportedSettings reports the keys.
	Redis *RemovedSection `yaml:"redis,omitempty"`
	Kafka *RemovedSection `yaml:"kafka,omitempty"`
}

// legacyEventBusEnvPrefixes are the prefixes of the environment variables of
// the removed Redis and Kafka event bus settings.
var legacyEventBusEnvPrefixes = []string{"INDEXER_EVENTBUS_REDIS_", "INDEXER_EVENTBUS_KAFKA_"}

// webSocketHubEnv is the variable of the removed api.enable_websocket.
const webSocketHubEnv = "INDEXER_API_WEBSOCKET"

// removedEnv returns the names of the set variables that carry one of
// legacyEventBusEnvPrefixes or are webSocketHubEnv, sorted.
func removedEnv() []string {
	var names []string
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if value == "" {
			continue
		}
		if name == webSocketHubEnv {
			names = append(names, name)
		}
		for _, prefix := range legacyEventBusEnvPrefixes {
			if strings.HasPrefix(name, prefix) {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// legacyEnvNames returns the recorded legacy variable names with the prefix.
func (c *Config) legacyEnvNames(prefix string) []string {
	var out []string
	for _, name := range c.removedEnv {
		if strings.HasPrefix(name, prefix) {
			out = append(out, name)
		}
	}
	return out
}
