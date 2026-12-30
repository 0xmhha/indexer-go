package config

import (
	"fmt"
	"os"
	"slices"
	"strconv"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/constants"
)

// MCPConfig is the MCP endpoint of the API server (POST /mcp). The mcp
// command, which serves standard input and output, reads none of it.
type MCPConfig struct {
	// Enabled serves /mcp. Only an API process (node.role api) may, and it
	// needs api.enabled and an API key holding agent_read.
	Enabled bool `yaml:"enabled"`
	// CallsPerMinute is the calls one API key may make a minute of the
	// methods that read data (tools/call, resources/read, prompts/get);
	// 60, at most 600.
	CallsPerMinute int `yaml:"calls_per_minute"`
	// ConcurrentCalls is the calls of one key that run or wait at once; 2,
	// at most 8.
	ConcurrentCalls int `yaml:"concurrent_calls"`
	// MaxAnswerBytes is the largest answer of a call; 65536, from 1024 to
	// 65536.
	MaxAnswerBytes int `yaml:"max_answer_bytes"`
}

// setDefaults fills the quotas that are not set.
func (m *MCPConfig) setDefaults() {
	if m.CallsPerMinute == 0 {
		m.CallsPerMinute = constants.DefaultMCPCallsPerMinute
	}
	if m.ConcurrentCalls == 0 {
		m.ConcurrentCalls = constants.DefaultMCPConcurrentCalls
	}
	if m.MaxAnswerBytes == 0 {
		m.MaxAnswerBytes = constants.MaxMCPAnswerBytes
	}
}

// loadMCPEnv reads the variables of the MCP endpoint.
func (c *Config) loadMCPEnv() error {
	if v := os.Getenv("INDEXER_MCP_ENABLED"); v != "" {
		val, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_MCP_ENABLED: %w", err)
		}
		c.MCP.Enabled = val
	}
	if v := os.Getenv("INDEXER_MCP_CALLS_PER_MINUTE"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_MCP_CALLS_PER_MINUTE: %w", err)
		}
		c.MCP.CallsPerMinute = val
	}
	if v := os.Getenv("INDEXER_MCP_CONCURRENT_CALLS"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_MCP_CONCURRENT_CALLS: %w", err)
		}
		c.MCP.ConcurrentCalls = val
	}
	if v := os.Getenv("INDEXER_MCP_MAX_ANSWER_BYTES"); v != "" {
		val, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid INDEXER_MCP_MAX_ANSWER_BYTES: %w", err)
		}
		c.MCP.MaxAnswerBytes = val
	}
	return nil
}

// validateMCP checks the MCP endpoint. A quota over its bound is refused,
// not lowered. 0 is the default, as SetDefaults fills it.
func (c *Config) validateMCP() error {
	m := c.MCP
	if m.CallsPerMinute < 0 || m.CallsPerMinute > constants.MaxMCPCallsPerMinute {
		return fmt.Errorf("mcp.calls_per_minute must be from 1 to %d", constants.MaxMCPCallsPerMinute)
	}
	if m.ConcurrentCalls < 0 || m.ConcurrentCalls > constants.MaxMCPConcurrentCalls {
		return fmt.Errorf("mcp.concurrent_calls must be from 1 to %d", constants.MaxMCPConcurrentCalls)
	}
	if m.MaxAnswerBytes != 0 && (m.MaxAnswerBytes < constants.MinMCPAnswerBytes || m.MaxAnswerBytes > constants.MaxMCPAnswerBytes) {
		return fmt.Errorf("mcp.max_answer_bytes must be from %d to %d", constants.MinMCPAnswerBytes, constants.MaxMCPAnswerBytes)
	}
	if !m.Enabled {
		return nil
	}
	// The role also gives one PostgreSQL database and one chain.
	if role := c.NodeRole(); role != RoleAPI {
		return fmt.Errorf("mcp.enabled needs node.role %s, not %s: it serves a database another process indexes, one chain", RoleAPI, role)
	}
	if c.DeclaredMode() {
		return fmt.Errorf("mcp.enabled does not apply to indexer.mode %s: its tools read whole blocks", ModeDeclared)
	}
	if !c.API.Enabled {
		return fmt.Errorf("mcp.enabled needs api.enabled: /mcp is served by the API server")
	}
	for label := range c.API.Keys {
		if slices.Contains(c.API.KeyScopes[label], string(middleware.ScopeAgentRead)) {
			return nil
		}
	}
	return fmt.Errorf("mcp.enabled needs a key of api.keys that holds %s (api.key_scopes): no one could use /mcp", middleware.ScopeAgentRead)
}
