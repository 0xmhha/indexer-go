package cli

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
)

// childEnv makes the test binary run the command line, so that a test can
// talk to a real process over pipes and see everything it writes.
const childEnv = "INDEXER_CLI_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		os.Exit(Main())
	}
	os.Exit(m.Run())
}

func TestMCPNeedsAnAPIProcessOnPostgreSQL(t *testing.T) {
	pebble := configFile(t, baseConfig)
	ingest := configFile(t, strings.Replace(baseConfig, "database:\n",
		"database:\n  driver: postgres\n  postgres:\n    dsn: \"postgres://localhost/x\"\n", 1))
	for path, want := range map[string]string{pebble: "node.role", ingest: "node.role"} {
		r := run(t, nil, "mcp", "--config", path)
		require.Equal(t, exitFailure, r.code, r.stderr)
		require.Contains(t, r.stderr, want)
		require.Empty(t, r.stdout)
		require.False(t, r.started)
	}
	r := run(t, nil, "mcp", "extra")
	require.Equal(t, exitUsage, r.code, r.stderr)
	require.Empty(t, r.stdout)
}

// TestMCPOverStdio runs both eras' sequences against the command as a
// process. It needs INDEXER_TEST_POSTGRES.
func TestMCPOverStdio(t *testing.T) {
	dsn := os.Getenv("INDEXER_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("needs INDEXER_TEST_POSTGRES")
	}
	const schema = "cli_mcp"
	store, err := postgres.Open(t.Context(), postgres.Options{DSN: dsn, Schema: schema, MaxConns: 2})
	require.NoError(t, err)
	require.NoError(t, store.Close())

	var nodeCalls atomic.Int64
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nodeCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer node.Close()

	config := func(schema string) string {
		return configFile(t, `rpc:
  endpoint: "`+node.URL+`"
database:
  driver: postgres
  postgres:
    dsn: "`+dsn+`"
    schema: "`+schema+`"
node:
  role: api
log:
  format: console
  level: debug
`)
	}

	for _, stop := range []string{"end of input", "signal"} {
		cmd := exec.Command(os.Args[0], "mcp", "--config", config(schema))
		cmd.Env = append(os.Environ(), childEnv+"=1")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		in, err := cmd.StdinPipe()
		require.NoError(t, err)
		out, err := cmd.StdoutPipe()
		require.NoError(t, err)
		require.NoError(t, cmd.Start())
		kill := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })

		lines := bufio.NewReader(out)
		ask := func(line string) map[string]any {
			_, err := io.WriteString(in, line+"\n")
			require.NoError(t, err)
			answer, err := lines.ReadString('\n')
			require.NoError(t, err, stderr.String())
			var m map[string]any
			require.NoError(t, json.Unmarshal([]byte(answer), &m), answer)
			require.NotContains(t, m, "error", answer)
			return m["result"].(map[string]any)
		}
		const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
		require.Contains(t, ask(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+meta+`}}`), "supportedVersions")
		// Which tools, resources and prompts there are is checked where
		// they are registered (pkg/app); here one of each reaches the client.
		names := func(result map[string]any, list, member string) (out []string) {
			for _, item := range result[list].([]any) {
				out = append(out, item.(map[string]any)[member].(string))
			}
			return out
		}
		tools := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{` + meta + `}}`)
		require.Contains(t, names(tools, "tools", "name"), "indexer_get_status")
		// A database that has indexed nothing is a normal answer.
		status := ask(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"indexer_get_status",` + meta + `}}`)
		require.Equal(t, false, status["structuredContent"].(map[string]any)["found"])
		require.EqualValues(t, 0, status["structuredContent"].(map[string]any)["height"])
		require.Equal(t, "2025-06-18", ask(`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)["protocolVersion"])
		_, err = io.WriteString(in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
		require.NoError(t, err)
		ask(`{"jsonrpc":"2.0","id":4,"method":"ping"}`)
		resources := ask(`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`)
		require.Contains(t, names(resources, "resources", "uri"), "indexer://status")
		prompts := ask(`{"jsonrpc":"2.0","id":6,"method":"prompts/list"}`)
		require.Contains(t, names(prompts, "prompts", "name"), "audit_address_risk")

		if stop == "signal" {
			require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
		} else {
			require.NoError(t, in.Close())
		}
		rest, err := io.ReadAll(lines)
		require.NoError(t, err)
		require.Empty(t, string(rest))
		require.NoError(t, cmd.Wait(), stderr.String())
		kill.Stop()
		require.Contains(t, stderr.String(), "MCP", "logs go to stderr")
	}
	// A client that closed the output is a failed write, not a death by
	// SIGPIPE: the command reports it and ends itself.
	cmd := exec.Command(os.Args[0], "mcp", "--config", config(schema))
	cmd.Env = append(os.Environ(), childEnv+"=1")
	var failed strings.Builder
	cmd.Stderr = &failed
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	kill := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	defer kill.Stop()
	require.NoError(t, out.Close())
	_, err = io.WriteString(in, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	require.NoError(t, err)
	var exit *exec.ExitError
	require.ErrorAs(t, cmd.Wait(), &exit, failed.String())
	require.Equal(t, exitFailure, exit.ExitCode(), "%s: %s", exit, failed.String())
	require.Contains(t, failed.String(), "mcp: write")
	require.Zero(t, nodeCalls.Load(), "the node is never asked")

	// The database is only read: a missing schema is not created.
	cmd = exec.Command(os.Args[0], "mcp", "--config", config("cli_mcp_missing"))
	cmd.Env = append(os.Environ(), childEnv+"=1")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Stdin = strings.NewReader("")
	err = cmd.Run()
	require.ErrorAs(t, err, &exit, stderr.String())
	require.Equal(t, exitFailure, exit.ExitCode(), stderr.String())
	require.Empty(t, stdout.String())
}
