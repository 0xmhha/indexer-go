package config

import (
	"time"
)

// SystemContractsConfig holds system contracts verification configuration
type SystemContractsConfig struct {
	// Enabled determines whether to initialize system contract verifications
	Enabled bool `yaml:"enabled"`
	// SourcePath is the path to the directory containing v1/*.sol files
	// e.g., "/path/to/go-stablenet/systemcontracts/solidity"
	SourcePath string `yaml:"source_path"`
	// IncludeAbstracts determines whether to include abstract contracts in the source code
	IncludeAbstracts bool `yaml:"include_abstracts"`
}

// LogConfig holds logging configuration
type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// IndexerConfig holds indexer-specific configuration
type IndexerConfig struct {
	// AcquisitionQueue continuously acquires state before ordered processing.
	AcquisitionQueue bool  `yaml:"acquisition_queue"`
	QueueBlocks      int   `yaml:"queue_blocks"`
	QueueMaxBytes    int64 `yaml:"queue_max_bytes"`
	// StatePrefetch prepares state reads outside the ordered writer (opt-in).
	StatePrefetch   bool `yaml:"state_prefetch"`
	PipelineMetrics bool `yaml:"pipeline_metrics"`
	StateWorkers    int  `yaml:"state_workers"`
	StateBatchSize  int  `yaml:"state_batch_size"`
	// StateMaxBytes caps retained preparation payload per block.
	StateMaxBytes int64  `yaml:"state_max_bytes"`
	Workers       int    `yaml:"workers"`
	ChunkSize     int    `yaml:"chunk_size"`
	StartHeight   uint64 `yaml:"start_height"`
	// AtomicBlock and ProfileSource selected the legacy write path and the
	// legacy go-ethereum client path when false. Both paths were removed
	// after v0.1.0: blocks are always indexed in one storage transaction
	// and decoded by the node's chain profile. The settings are kept only
	// so that a configuration still setting them to false is rejected
	// instead of silently ignored.
	AtomicBlock   *bool `yaml:"atomic_block"`
	ProfileSource *bool `yaml:"profile_source"`
	// PollInterval is how long the live loop waits before asking the node
	// for a new head once it has caught up (default 50ms). It bounds the
	// delay between a block appearing on the node and indexing starting.
	PollInterval time.Duration `yaml:"poll_interval"`
	// Finality selects how far the live loop indexes: "head" (default,
	// newest block; reorganizations are rolled back), "confirmations"
	// (head minus Confirmations) or "finalized" (the node's finalized
	// block). Rollback stays active under every policy.
	Finality string `yaml:"finality"`
	// Confirmations is how many blocks behind the head the live loop stays
	// with finality "confirmations".
	Confirmations uint64 `yaml:"confirmations"`
	// OrphanRetention is how many reorganization records are kept with the
	// blocks they removed (default 1000); older ones are deleted when a new
	// reorganization is recorded. 0 keeps them all.
	OrphanRetention uint64 `yaml:"orphan_retention"`
	// Mode selects what is ingested: "full" (default) stores every block,
	// transaction, receipt and log for the explorer; "declared" reads only
	// the headers and the logs of the tables declared in features.records
	// and stores those headers and records (refactoring plan R6-1).
	Mode string `yaml:"mode"`
}

// Ingest modes (indexer.mode).
const (
	ModeFull     = "full"
	ModeDeclared = "declared"
)

// DeclaredMode reports whether only declared data is ingested.
func (c *Config) DeclaredMode() bool { return c.Indexer.Mode == ModeDeclared }

// Node roles (node.role).
const (
	RoleAll    = "all"
	RoleIngest = "ingest"
	RoleAPI    = "api"
)

// NodeRole returns the configured role, with the former names writer and
// reader mapped to ingest and api.
func (c *Config) NodeRole() string {
	switch c.Node.Role {
	case "", RoleAll:
		return RoleAll
	case "writer":
		return RoleIngest
	case "reader":
		return RoleAPI
	}
	return c.Node.Role
}

// NodeConfig holds configuration for multi-node deployment
type NodeConfig struct {
	// ID is the unique identifier for this node. It names the node's
	// consumer group of the change stream (refactoring plan R3-2), so a
	// restarted node resumes where it stopped. Defaults to the hostname.
	ID string `yaml:"id"`
	// Role is what the process runs (refactoring plan R4-1): RoleAll
	// (indexing and the API), RoleIngest (indexing; the HTTP server serves
	// only health and metrics) or RoleAPI (the API over a database another
	// process indexes, opened read-only). "writer" and "reader" are the
	// former names of ingest and api.
	Role string `yaml:"role"`
	// Priority is used for leader election (higher = more likely to be leader)
	Priority int `yaml:"priority"`
}

// VerifierConfig holds contract verification configuration
type VerifierConfig struct {
	// Enabled indicates whether contract verification is active
	Enabled bool `yaml:"enabled"`
	// SolcBinDir is the directory for Solidity compiler binaries
	SolcBinDir string `yaml:"solc_bin_dir"`
	// SolcCacheDir is the directory for caching compiled results
	SolcCacheDir string `yaml:"solc_cache_dir"`
	// MaxCompilationTime is the maximum time for a single compilation (in seconds)
	MaxCompilationTime int `yaml:"max_compilation_time"`
	// AutoDownload automatically downloads missing compiler versions
	AutoDownload bool `yaml:"auto_download"`
	// AllowedVersions limits the solc versions that are compiled with and
	// downloaded; empty permits all
	AllowedVersions []string `yaml:"allowed_versions"`
	// AllowMetadataVariance allows metadata hash differences in bytecode comparison
	AllowMetadataVariance bool `yaml:"allow_metadata_variance"`
}

// AccountAbstractionConfig holds EIP-4337 Account Abstraction indexing configuration
type AccountAbstractionConfig struct {
	// Enabled indicates whether AA event indexing is active
	Enabled bool `yaml:"enabled"`
	// EntryPointAddresses is not supported (UnsupportedSettings): it names no
	// versions and cannot differ between chains. EntryPoints are configured
	// in features.aa.erc4337.entry_points.
	EntryPointAddresses []string `yaml:"entry_point_addresses"`
}
