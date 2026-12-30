package app

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

const mcpAgentKey = "agent-key-0123456789abcdef01"

// TestMCPOverHTTPOfAnAPIProcess: an API process with mcp.enabled serves both
// eras' sequences at /mcp to a key that holds agent_read. It needs
// PostgreSQL.
func TestMCPOverHTTPOfAnAPIProcess(t *testing.T) {
	postgresDSN(t)
	srv := testchain.NewServer(testchain.BuildDefault().Chain)
	defer srv.Close()
	dir := t.TempDir()

	ingest, err := NewApp(roleConfig(t, srv.URL(), dir, config.RoleIngest, "ingest"), zap.NewNop(), false, "")
	require.NoError(t, err)
	ingest.Shutdown()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	cfg := roleConfig(t, srv.URL(), dir, config.RoleAPI, "api")
	cfg.API.Enabled, cfg.API.Host, cfg.API.Port = true, "127.0.0.1", port
	cfg.API.Keys = map[string]string{"agent": mcpAgentKey}
	cfg.API.KeyScopes = map[string][]string{"agent": {"agent_read"}}
	cfg.MCP.Enabled = true
	cfg.MCP.CallsPerMinute = 3 // the calls below, and no more
	require.NoError(t, cfg.Validate())
	core, logs := observer.New(zapcore.DebugLevel)
	api, err := NewApp(cfg, zap.New(core), false, "")
	require.NoError(t, err)
	defer api.Shutdown()

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	url := "http://127.0.0.1:" + strconv.Itoa(port) + "/mcp"
	require.Eventually(t, func() bool {
		resp, err := client.Get(url)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusUnauthorized
	}, 10*time.Second, 20*time.Millisecond)

	ask := func(body string, headers map[string]string, status int) string {
		r, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		require.NoError(t, err)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Authorization", "Bearer "+mcpAgentKey)
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		resp, err := client.Do(r)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode, string(data))
		return string(data)
	}
	modern := func(method, params, name string, status int) string {
		headers := map[string]string{"MCP-Protocol-Version": "2026-07-28", "Mcp-Method": method}
		if name != "" {
			headers["Mcp-Name"] = name
		}
		if params != "" {
			params += ","
		}
		return ask(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{`+params+
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`, headers, status)
	}
	require.Contains(t, modern("server/discover", "", "", 200), "supportedVersions")
	require.Contains(t, modern("tools/list", "", "", 200), `"name":"indexer_get_status"`)
	require.Contains(t, modern("tools/call", `"name":"none"`, "none", 200), "unknown tool")
	require.Contains(t, modern("resources/list", "", "", 200), `"uri":"indexer://status"`)
	require.Contains(t, modern("resources/read", `"uri":"test://none"`, "test://none", 200), "-32602")
	require.Contains(t, modern("prompts/get", `"name":"none"`, "none", 200), "unknown prompt")

	require.Contains(t, ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, nil, 200), `"protocolVersion":"2025-06-18"`)
	legacy := map[string]string{"MCP-Protocol-Version": "2025-06-18"}
	require.Empty(t, ask(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, legacy, 202))
	require.Contains(t, ask(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, legacy, 200), `"name":"indexer_trace_fund_flow"`)
	require.Contains(t, ask(`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`, legacy, 200), `"uri":"indexer://status"`)
	require.Contains(t, ask(`{"jsonrpc":"2.0","id":4,"method":"prompts/list"}`, legacy, 200), `"name":"audit_address_risk"`)

	// The quota of the configuration is the server's.
	require.Contains(t, ask(`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"test://none"}}`, legacy, 429), "a minute")

	for _, entry := range logs.All() {
		require.NotContains(t, entry.Message+fmt.Sprint(entry.ContextMap()), mcpAgentKey)
	}
}

// The limits of the configuration and of the pool are those of the server,
// and one key cannot take every slot of it.
func TestMCPServerLimits(t *testing.T) {
	build := func(maxConns int32, concurrent int) (mcp.Config, int) {
		cfg := config.NewConfig()
		cfg.Database.Postgres = config.PostgresConfig{DSN: "postgres://localhost/x", MaxConns: maxConns}
		cfg.MCP = config.MCPConfig{Enabled: true, CallsPerMinute: 600, ConcurrentCalls: concurrent, MaxAnswerBytes: 2048}
		core, logs := observer.New(zapcore.InfoLevel)
		out, err := (&App{config: cfg, logger: zap.New(core)}).httpMCPConfig()
		require.NoError(t, err)
		return out, logs.FilterMessageSnippet("mcp.concurrent_calls").Len()
	}
	atOnce := func(q mcp.Quota) int {
		n := 0
		for ; n < 20; n++ {
			if _, refused := q.Admit("one"); refused != nil {
				break
			}
		}
		return n
	}
	for _, tc := range []struct {
		maxConns              int32
		concurrent            int
		slots, perKey, logged int
	}{
		{1, 2, 1, 1, 1},
		{4, 2, 2, 1, 1},
		{6, 2, 3, 2, 0},
		{6, 8, 3, 2, 1},
		{40, 8, 20, 8, 0},
		{4, 0, 2, 1, 1},
	} {
		cfg, logged := build(tc.maxConns, tc.concurrent)
		require.Equal(t, tc.slots, cfg.Limits.MaxConcurrent, "%+v", tc)
		require.Equal(t, 2048, cfg.Limits.MaxAnswerBytes, "%+v", tc)
		require.Equal(t, tc.perKey, atOnce(cfg.Quota), "%+v", tc)
		require.Equal(t, tc.logged, logged, "%+v", tc)
	}
}

// The calls of MCP take at most half the pool, whatever gives its size.
func TestMCPPoolSize(t *testing.T) {
	size := func(dsn string, maxConns int32) int32 {
		n, err := postgresPoolSize(&config.DatabaseConfig{Postgres: config.PostgresConfig{DSN: dsn, MaxConns: maxConns}})
		require.NoError(t, err)
		return n
	}
	require.EqualValues(t, 9, size("postgres://localhost/x?pool_max_conns=20", 9))
	require.EqualValues(t, 20, size("postgres://localhost/x?pool_max_conns=20", 0))
	require.Positive(t, size("postgres://localhost/x", 0))
	_, err := postgresPoolSize(&config.DatabaseConfig{Postgres: config.PostgresConfig{DSN: "postgres://u:pass-word@localhost:bad/x"}})
	require.EqualError(t, err, "database.postgres.dsn cannot be parsed")
}
