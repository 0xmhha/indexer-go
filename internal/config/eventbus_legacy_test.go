package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// legacySecretMarker stands for a password; it must never reach a warning.
const legacySecretMarker = "marker-not-a-real-password"

const legacyEventBusBase = "rpc:\n  endpoint: \"http://127.0.0.1:8545\"\ndatabase:\n  path: \"/tmp/indexer-test\"\n"

const legacyEventBusYAML = legacyEventBusBase + `eventbus:
  type: local
  redis:
    enabled: true
    addresses: ["redis.invalid:6379"]
    db: 2
    pool_size: 50
    tls:
      enabled: true
  kafka:
    enabled: true
    brokers: ["kafka.invalid:9092"]
    topic: events
`

func warningsMentioning(cfg *Config, key string) []string {
	var out []string
	for _, w := range cfg.UnsupportedSettings() {
		if strings.Contains(w, key) {
			out = append(out, w)
		}
	}
	return out
}

// Config files written when the Redis and Kafka event bus settings existed
// still load. The sections are ignored and reported.
func TestLegacyEventBusKeysLoadAndWarn(t *testing.T) {
	cfg, err := Load(writeConfig(t, legacyEventBusYAML))
	require.NoError(t, err)
	require.Len(t, warningsMentioning(cfg, "eventbus.redis"), 1)
	require.Len(t, warningsMentioning(cfg, "eventbus.kafka"), 1)
	require.Equal(t, "local", cfg.EventBus.Type)
}

func TestNoLegacyEventBusKeysNoWarning(t *testing.T) {
	cfg, err := Load(writeConfig(t, legacyEventBusBase))
	require.NoError(t, err)
	require.Empty(t, cfg.UnsupportedSettings())
}

// Environment variables of the removed Redis and Kafka settings are ignored
// and reported, even where a value would not have parsed.
func TestLegacyEventBusEnvIsReported(t *testing.T) {
	t.Setenv("INDEXER_EVENTBUS_REDIS_ENABLED", "true")
	t.Setenv("INDEXER_EVENTBUS_REDIS_ADDRESSES", "redis.invalid:6379")
	t.Setenv("INDEXER_EVENTBUS_KAFKA_BROKERS", "kafka.invalid:9092")
	t.Setenv("INDEXER_EVENTBUS_REDIS_PASSWORD", legacySecretMarker)
	t.Setenv("INDEXER_EVENTBUS_KAFKA_SASL_PASSWORD", legacySecretMarker)

	cfg := NewConfig()
	require.NoError(t, cfg.LoadFromEnv())
	require.Len(t, warningsMentioning(cfg, "INDEXER_EVENTBUS_REDIS_"), 1)
	require.Len(t, warningsMentioning(cfg, "INDEXER_EVENTBUS_KAFKA_"), 1)
	// The warning names the variables and never their values.
	for _, w := range cfg.UnsupportedSettings() {
		require.NotContains(t, w, legacySecretMarker)
		require.NotContains(t, w, "redis.invalid")
		require.NotContains(t, w, "kafka.invalid")
	}
}
