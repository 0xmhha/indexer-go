package config

// This file names only ChainConfig fields, so it compiles unchanged in a
// package whose ChainConfig has the same fields: the expected messages
// were checked against the manager's validation before it moved here
// (internal/multichain at 74cf7283).

// chainValidateCase breaks a valid chain entry and names the error
// ChainConfig.Validate returns for it.
type chainValidateCase struct {
	name   string
	mutate func(*ChainConfig)
	want   string
}

// validChainEntry is an entry ChainConfig.Validate accepts.
func validChainEntry() ChainConfig {
	return ChainConfig{ID: "fake-chain", Name: "Fake Chain", RPCEndpoint: "http://127.0.0.1:1", ChainID: 4242}
}

func intPtr(v int) *int       { return &v }
func int64Ptr(v int64) *int64 { return &v }

const (
	msgQueueLimits = "invalid acquisition queue limits"
	msgStateBatch  = "state_batch_size must be between 1 and 64 (0 defaults to 1)"
	msgIDRequired  = "id is required"
	msgInvalidID   = `invalid id "../x": use letters, digits, '.', '_' and '-', starting with a letter or digit (it names the chain's database directory)`
	msgName        = "name is required"
	msgRPC         = "rpc_endpoint is required"
	msgChainID     = "chain_id is required"
	msgAdapter     = "invalid adapter_type: no-such-profile (use auto, anvil, or a registered chain profile or alias)"
)

// chainValidateCases lists every error path of ChainConfig.Validate, then
// adjacent checks broken in pairs: each pair breaks two different fields,
// and the earlier check's message must win.
func chainValidateCases() []chainValidateCase {
	return []chainValidateCase{
		{"queue blocks negative", func(c *ChainConfig) { c.QueueBlocks = intPtr(-1) }, msgQueueLimits},
		{"queue blocks over the cap", func(c *ChainConfig) { c.QueueBlocks = intPtr(65537) }, msgQueueLimits},
		{"queue bytes negative", func(c *ChainConfig) { c.QueueMaxBytes = int64Ptr(-1) }, msgQueueLimits},
		{"state batch negative", func(c *ChainConfig) { c.StateBatchSize = intPtr(-1) }, msgStateBatch},
		{"state batch over 64", func(c *ChainConfig) { c.StateBatchSize = intPtr(65) }, msgStateBatch},
		{"id empty", func(c *ChainConfig) { c.ID = "" }, msgIDRequired},
		{"id invalid", func(c *ChainConfig) { c.ID = "../x" }, msgInvalidID},
		{"name empty", func(c *ChainConfig) { c.Name = "" }, msgName},
		{"rpc endpoint empty", func(c *ChainConfig) { c.RPCEndpoint = "" }, msgRPC},
		{"chain id zero", func(c *ChainConfig) { c.ChainID = 0 }, msgChainID},
		{"adapter unknown", func(c *ChainConfig) { c.AdapterType = "no-such-profile" }, msgAdapter},

		{"queue before state batch", func(c *ChainConfig) { c.QueueBlocks = intPtr(-1); c.StateBatchSize = intPtr(65) }, msgQueueLimits},
		{"state batch before id empty", func(c *ChainConfig) { c.StateBatchSize = intPtr(65); c.ID = "" }, msgStateBatch},
		{"state batch before id invalid", func(c *ChainConfig) { c.StateBatchSize = intPtr(65); c.ID = "../x" }, msgStateBatch},
		{"id empty before name", func(c *ChainConfig) { c.ID = ""; c.Name = "" }, msgIDRequired},
		{"id invalid before name", func(c *ChainConfig) { c.ID = "../x"; c.Name = "" }, msgInvalidID},
		{"name before rpc endpoint", func(c *ChainConfig) { c.Name = ""; c.RPCEndpoint = "" }, msgName},
		{"rpc endpoint before chain id", func(c *ChainConfig) { c.RPCEndpoint = ""; c.ChainID = 0 }, msgRPC},
		{"chain id before adapter", func(c *ChainConfig) { c.ChainID = 0; c.AdapterType = "no-such-profile" }, msgChainID},
	}
}
