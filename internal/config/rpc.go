package config

import (
	"time"

	"github.com/0xmhha/indexer-go/pkg/feed"
)

// RPCConfig holds RPC client configuration
type RPCConfig struct {
	// CoalesceReads combines concurrent read envelopes without caching responses.
	CoalesceReads bool `yaml:"coalesce_reads"`
	// Endpoint is the node's JSON-RPC URL, or "replay:///dir" to serve a
	// recorded archive instead of a node (internal/source/replay).
	Endpoint string        `yaml:"endpoint"`
	Timeout  time.Duration `yaml:"timeout"`
	// RecordDir, when set, records every JSON-RPC call to the node into an
	// archive in this directory while indexing.
	RecordDir string `yaml:"record_dir"`
	// FallbackEndpoints are further HTTP(S) JSON-RPC URLs of the same chain.
	// Calls go to Endpoint and fail over to them in order when it does not
	// answer (pkg/rpcpool).
	FallbackEndpoints []string `yaml:"fallback_endpoints"`
	// RateLimit caps JSON-RPC requests per second to the nodes (0: none).
	RateLimit float64 `yaml:"rate_limit"`
	// WSEndpoint, when set, is a WebSocket URL whose newHeads subscription
	// wakes the live loop as soon as a block arrives; polling continues.
	WSEndpoint string `yaml:"ws_endpoint"`
}

// SourceConfig selects where block data comes from besides the node.
type SourceConfig struct {
	Execution      *ExecutionSourceConfig `yaml:"execution,omitempty"`
	Feed           *feed.Config           `yaml:"feed,omitempty"`
	NodeFeedSocket string                 `yaml:"node_feed_socket"`
	// EraDir, when set, reads the blocks held by the era1 archives in this
	// directory (exported by the node client) from the files, and every
	// later block from the node. Requires indexer.profile_source.
	EraDir string `yaml:"era_dir"`
}
