package config

import (
	"gopkg.in/yaml.v3"
)

// WatchlistConfig is kept so that a configuration enabling the watchlist,
// which was removed after v0.1.0, is reported (UnsupportedSettings).
type WatchlistConfig struct {
	Enabled bool `yaml:"enabled"`
}

// ResilienceConfig is kept so that a configuration enabling WebSocket
// resilience, which was removed after v0.1.0, is reported.
type ResilienceConfig struct {
	Enabled bool `yaml:"enabled"`
}

// RemovedSection is the placeholder of a config section whose feature was
// removed. It accepts any content and keeps none, so strict decoding does not
// reject files that still carry the section.
type RemovedSection struct{}

// UnmarshalYAML discards the section's content.
func (*RemovedSection) UnmarshalYAML(*yaml.Node) error { return nil }
