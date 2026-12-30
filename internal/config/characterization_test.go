package config

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update", false, "rewrite the files under testdata/")

// envVar is one environment variable LoadFromEnv reads. Value is a
// representative setting; Invalid is a value LoadFromEnv rejects, empty for
// variables that take any string. The table lists the variables in the order
// LoadFromEnv reads them, which decides which error is reported first when
// several values are invalid (TestLoadFromEnvErrorOrder).
type envVar struct {
	Name    string
	Value   string
	Invalid string
}

var envVars = []envVar{
	{"INDEXER_RPC_ENDPOINT", "http://rpc.test:8545", ""},
	{"INDEXER_FINALITY", "confirmations", ""},
	{"INDEXER_MODE", "declared", ""},
	{"INDEXER_CONFIRMATIONS", "12", "twelve"},
	{"INDEXER_ORPHAN_RETENTION", "77", "-1"},
	{"INDEXER_EVENTBUS_OUTBOX", "false", "maybe"},
	{"INDEXER_EVENTBUS_OUTBOX_RETENTION", "88", "many"},
	{"INDEXER_POLL_INTERVAL", "250ms", "soon"},
	{"INDEXER_RPC_FALLBACK_ENDPOINTS", "http://fb1.test:1, http://fb2.test:2,,", ""},
	{"INDEXER_RPC_RATE_LIMIT", "2.5", "fast"},
	{"INDEXER_RPC_WS_ENDPOINT", "ws://rpc.test:8546", ""},
	{"INDEXER_RPC_RECORD_DIR", "/fake/record", ""},
	{"INDEXER_SOURCE_ERA_DIR", "/fake/era", ""},
	{"INDEXER_RPC_TIMEOUT", "45s", "slow"},
	{"INDEXER_DB_PATH", "/fake/db", ""},
	{"INDEXER_DB_READONLY", "true", "maybe"},
	{"INDEXER_DB_DRIVER", "postgres", ""},
	{"INDEXER_DB_POSTGRES_DSN", "postgres://fake-user:fake-pass@db.test:5432/fake", ""},
	{"INDEXER_DB_POSTGRES_SCHEMA", "fake_schema", ""},
	{"INDEXER_DB_CACHE_MB", "64", "big"},
	{"INDEXER_DB_POSTGRES_MAX_CONNS", "4", "99999999999"},
	{"INDEXER_LOG_LEVEL", "debug", ""},
	{"INDEXER_LOG_FORMAT", "console", ""},
	{"INDEXER_WORKERS", "7", "many"},
	{"INDEXER_CHUNK_SIZE", "33", "large"},
	{"INDEXER_START_HEIGHT", "1234", "-5"},
	{"INDEXER_ATOMIC_BLOCK", "true", "maybe"},
	{"INDEXER_PROFILE_SOURCE", "true", "maybe"},
	{"INDEXER_FEATURES", "feat.one, -feat.two,,feat.three", ""},
	{"INDEXER_API_ENABLED", "true", "maybe"},
	{"INDEXER_API_HOST", "api.test", ""},
	{"INDEXER_API_PORT", "9090", "port"},
	{"INDEXER_API_GRAPHQL", "true", "maybe"},
	{"INDEXER_API_JSONRPC", "true", "maybe"},
	{"INDEXER_API_WEBSOCKET", "true", "maybe"},
	{"INDEXER_API_WEBSOCKET_KEEPALIVE", "false", "maybe"},
	{"INDEXER_API_REST", "false", "maybe"},
	{"INDEXER_API_SUBSCRIPTION_ENGINE", "false", "maybe"},
	{"INDEXER_API_SUBSCRIPTION_MAX_CATCH_UP_READS", "5", "x"},
	{"INDEXER_API_MAX_SUBSCRIPTION_CONNECTIONS_PER_CLIENT", "7", "x"},
	{"INDEXER_API_SUBSCRIPTION_INIT_TIMEOUT", "9s", "9"},
	{"INDEXER_API_CORS_ENABLED", "true", "maybe"},
	{"INDEXER_API_CORS_ALLOWED_ORIGINS", "https://a.test, https://b.test,,", ""},
	{"INDEXER_API_KEYS", "alice:fake-key-alice-0000000000, bob:fake-key-bob-000000000000", "nocolon"},
	{"INDEXER_API_TRUSTED_PROXIES", "10.0.0.0/8, 192.0.2.1,,", ""},
	{"INDEXER_API_RATE_LIMIT_ENABLED", "false", "maybe"},
	{"INDEXER_API_RATE_LIMIT_PER_SECOND", "12.5", "fast"},
	{"INDEXER_API_RATE_LIMIT_BURST", "21", "burst"},
	{"INDEXER_API_GRAPHQL_MAX_DEPTH", "9", "deep"},
	{"INDEXER_API_GRAPHQL_MAX_COMPLEXITY", "999", "complex"},
	{"INDEXER_API_GRAPHQL_MAX_EXECUTION_TIME", "7s", "soon"},
	{"INDEXER_API_GRAPHQL_MAX_SUBSCRIPTION_CONNECTIONS", "1500", "lots"},
	{"INDEXER_API_GRAPHQL_MAX_SUBSCRIPTIONS_PER_CONNECTION", "25", "few"},
	{"INDEXER_API_JSONRPC_MAX_FILTERS_PER_CLIENT", "5", "some"},
	{"INDEXER_API_JSONRPC_MAX_EXECUTION_TIME", "7s", "soon"},
	{"INDEXER_API_MAX_OFFSET", "321", "far"},
	{"INDEXER_API_MAX_CONCURRENT_STATISTICS", "5", "two"},
	{"INDEXER_SYSTEM_CONTRACTS_ENABLED", "true", "maybe"},
	{"INDEXER_SYSTEM_CONTRACTS_SOURCE_PATH", "/fake/contracts", ""},
	{"INDEXER_SYSTEM_CONTRACTS_INCLUDE_ABSTRACTS", "true", "maybe"},
	{"INDEXER_MCP_ENABLED", "true", "maybe"},
	{"INDEXER_MCP_CALLS_PER_MINUTE", "120", "many"},
	{"INDEXER_MCP_CONCURRENT_CALLS", "4", "several"},
	{"INDEXER_MCP_MAX_ANSWER_BYTES", "4096", "large"},
	{"INDEXER_NOTIFICATIONS_ENABLED", "true", "maybe"},
	{"INDEXER_NOTIFICATIONS_WEBHOOK_ENABLED", "true", "maybe"},
	{"INDEXER_NOTIFICATIONS_EMAIL_ENABLED", "true", "maybe"},
	{"INDEXER_NOTIFICATIONS_SMTP_HOST", "smtp.test", ""},
	{"INDEXER_NOTIFICATIONS_SMTP_PORT", "2525", "port"},
	{"INDEXER_NOTIFICATIONS_SMTP_USERNAME", "fake-smtp-user", ""},
	{"INDEXER_NOTIFICATIONS_SMTP_PASSWORD", "fake-smtp-pass", ""},
	{"INDEXER_NOTIFICATIONS_EMAIL_FROM", "from@example.test", ""},
	{"INDEXER_NOTIFICATIONS_SLACK_ENABLED", "true", "maybe"},
	{"INDEXER_EVENTBUS_TYPE", "hybrid", ""},
	{"INDEXER_EVENTBUS_PUBLISH_BUFFER_SIZE", "11", "big"},
	{"INDEXER_EVENTBUS_SUBSCRIBER_BUFFER_SIZE", "22", "big"},
	{"INDEXER_EVENTBUS_HISTORY_SIZE", "33", "big"},
	{"INDEXER_NODE_ID", "node-test", ""},
	{"INDEXER_NODE_ROLE", "ingest", ""},
	{"INDEXER_NODE_PRIORITY", "3", "high"},
}

// clearIndexerEnv empties every INDEXER_ variable of the process so a test
// sees only the variables it sets (LoadFromEnv treats an empty value as unset).
func clearIndexerEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "INDEXER_") {
			t.Setenv(name, "")
		}
	}
}

func marshalConfig(t *testing.T, c *Config) []byte {
	t.Helper()
	b, err := json.MarshalIndent(c, "", "  ")
	require.NoError(t, err)
	return append(hideHostname(t, b), '\n')
}

// hostnamePlaceholder stands for the machine's host name, the default of
// node.id, so the goldens do not depend on (or record) the machine that
// generated them.
const hostnamePlaceholder = "HOSTNAME"

// hideHostname replaces the JSON string of this machine's host name with
// hostnamePlaceholder.
func hideHostname(t *testing.T, b []byte) []byte {
	t.Helper()
	h, err := os.Hostname()
	if err != nil || h == "" {
		return b
	}
	quoted, err := json.Marshal(h)
	require.NoError(t, err)
	placeholder, err := json.Marshal(hostnamePlaceholder)
	require.NoError(t, err)
	return bytes.ReplaceAll(b, quoted, placeholder)
}

// flatten returns the leaf values of a JSON document by path.
func flatten(prefix string, v any, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			flatten(prefix+"."+k, child, out)
		}
	case []any:
		for i, child := range x {
			flatten(fmt.Sprintf("%s[%d]", prefix, i), child, out)
		}
		if len(x) == 0 {
			out[prefix] = "[]"
		}
	default:
		b, _ := json.Marshal(x)
		out[prefix] = string(b)
	}
}

func flattenConfig(t *testing.T, c *Config) map[string]string {
	t.Helper()
	var doc any
	require.NoError(t, json.Unmarshal(marshalConfig(t, c), &doc))
	out := map[string]string{}
	flatten("", doc, out)
	return out
}

// changedPaths lists "path: old -> new" for the leaves that differ.
func changedPaths(before, after map[string]string) []string {
	seen := map[string]bool{}
	var lines []string
	for _, m := range []map[string]string{before, after} {
		for path := range m {
			if seen[path] {
				continue
			}
			seen[path] = true
			b, a := before[path], after[path]
			if b == "" {
				b = "(absent)"
			}
			if a == "" {
				a = "(absent)"
			}
			if b != a {
				lines = append(lines, fmt.Sprintf("%s: %s -> %s", path, b, a))
			}
		}
	}
	sort.Strings(lines)
	return lines
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run with -update to create %s", path)
	require.Equal(t, string(want), string(got), "%s differs; run with -update only for an intended change", path)
}

// envReadAllowedFiles lists the files that may call os.Environ: it scans the
// whole environment for the removed event bus variables (legacyEventBusEnv).
var envReadAllowedFiles = map[string]bool{"eventbus.go": true}

// TestEnvVarTableMatchesSource keeps the table complete. It parses every
// non-test file of the package and requires that each os.Getenv and
// os.LookupEnv call names an INDEXER_ variable with a row in envVars, that no
// row names a variable nothing reads, and that no other os call reads the
// environment (os.Environ is allowed only in envReadAllowedFiles).
func TestEnvVarTableMatchesSource(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	inTable := map[string]bool{}
	for _, v := range envVars {
		inTable[v.Name] = true
	}
	require.Len(t, envVars, 80)
	read := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "os" {
				return true
			}
			where := fset.Position(call.Pos()).String()
			switch sel.Sel.Name {
			case "Getenv", "LookupEnv":
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok {
					t.Errorf("%s: os.%s with a non-literal name; add its variables to envVars and teach this test", where, sel.Sel.Name)
					return true
				}
				env, _ := strconv.Unquote(lit.Value)
				read[env] = true
				if !inTable[env] {
					t.Errorf("%s: %s is read but has no row in envVars", where, env)
				}
			case "Environ":
				if !envReadAllowedFiles[name] {
					t.Errorf("%s: os.Environ outside envReadAllowedFiles", where)
				}
			case "ExpandEnv", "Expand":
				t.Errorf("%s: os.%s reads variables this test cannot list", where, sel.Sel.Name)
			}
			return true
		})
	}
	for name := range inTable {
		if !read[name] {
			t.Errorf("%s has a row in envVars but nothing reads it", name)
		}
	}
}

// TestLoadFromEnvGolden pins which Config fields each variable writes and
// what the complete environment produces.
func TestLoadFromEnvGolden(t *testing.T) {
	clearIndexerEnv(t)
	base := flattenConfig(t, NewConfig())

	var perVar strings.Builder
	touched := map[string]string{}
	for _, v := range envVars {
		t.Setenv(v.Name, v.Value)
		c := NewConfig()
		require.NoError(t, c.LoadFromEnv(), v.Name)
		lines := changedPaths(base, flattenConfig(t, c))
		require.NotEmpty(t, lines, "%s changed nothing", v.Name)
		fmt.Fprintf(&perVar, "%s=%s\n", v.Name, v.Value)
		for _, l := range lines {
			fmt.Fprintf(&perVar, "  %s\n", l)
			path, _, _ := strings.Cut(l, ": ")
			if other, dup := touched[path]; dup {
				t.Errorf("%s and %s both write %s; their order needs a pinned test", other, v.Name, path)
			}
			touched[path] = v.Name
		}
		t.Setenv(v.Name, "")
	}
	checkGolden(t, "env-vars.golden", []byte(perVar.String()))

	for _, v := range envVars {
		t.Setenv(v.Name, v.Value)
	}
	c := NewConfig()
	require.NoError(t, c.LoadFromEnv())
	checkGolden(t, "env-all.golden", marshalConfig(t, c))
}

// TestLoadFromEnvLegacyEventBus pins the removed Redis and Kafka variables:
// LoadFromEnv records their names and UnsupportedSettings reports them.
func TestLoadFromEnvLegacyEventBus(t *testing.T) {
	clearIndexerEnv(t)
	t.Setenv("INDEXER_EVENTBUS_REDIS_ADDR", "fake")
	t.Setenv("INDEXER_EVENTBUS_KAFKA_BROKERS", "fake")
	c := NewConfig()
	require.NoError(t, c.LoadFromEnv())
	require.Equal(t, []string{"INDEXER_EVENTBUS_KAFKA_BROKERS", "INDEXER_EVENTBUS_REDIS_ADDR"}, c.legacyEventBusEnv)
	require.Equal(t, []string{
		"INDEXER_EVENTBUS_REDIS_ADDR are ignored: the Redis and Kafka event buses were removed",
		"INDEXER_EVENTBUS_KAFKA_BROKERS are ignored: the Redis and Kafka event buses were removed",
	}, c.UnsupportedSettings())
}

// TestLoadFromEnvErrorsGolden pins the error text of every variable that
// parses its value.
func TestLoadFromEnvErrorsGolden(t *testing.T) {
	clearIndexerEnv(t)
	var out strings.Builder
	for _, v := range envVars {
		if v.Invalid == "" {
			continue
		}
		t.Setenv(v.Name, v.Invalid)
		err := NewConfig().LoadFromEnv()
		require.Error(t, err, v.Name)
		fmt.Fprintf(&out, "%s=%s\n  %s\n", v.Name, v.Invalid, err)
		t.Setenv(v.Name, "")
	}
	checkGolden(t, "env-errors.golden", []byte(out.String()))
}

// TestLoadFromEnvErrorOrder pins the order in which LoadFromEnv reads the
// variables: with every value invalid the first one in the table is
// reported, and fixing it reveals the next.
func TestLoadFromEnvErrorOrder(t *testing.T) {
	clearIndexerEnv(t)
	var parsed []envVar
	for _, v := range envVars {
		if v.Invalid != "" {
			parsed = append(parsed, v)
			t.Setenv(v.Name, v.Invalid)
		}
	}
	for _, v := range parsed {
		err := NewConfig().LoadFromEnv()
		require.Error(t, err)
		require.Contains(t, err.Error(), v.Name+":", "expected %s to be reported first", v.Name)
		t.Setenv(v.Name, "")
	}
	require.NoError(t, NewConfig().LoadFromEnv())
}

// TestDefaultsGolden pins the whole default configuration, with and without
// the NewConfig-only defaults.
func TestDefaultsGolden(t *testing.T) {
	var out strings.Builder
	out.WriteString("# NewConfig()\n")
	out.Write(marshalConfig(t, NewConfig()))
	out.WriteString("# (&Config{}).SetDefaults()\n")
	zero := &Config{}
	zero.SetDefaults()
	out.Write(marshalConfig(t, zero))
	checkGolden(t, "defaults.golden", []byte(out.String()))
}

// TestLoadUnvalidatedGolden pins the whole load path without a file:
// defaults, the environment, then SetDefaults. The second scenario sets
// variables to zero values, which SetDefaults must replace again.
func TestLoadUnvalidatedGolden(t *testing.T) {
	clearIndexerEnv(t)
	for _, v := range envVars {
		t.Setenv(v.Name, v.Value)
	}
	all, err := LoadUnvalidated("")
	require.NoError(t, err)

	clearIndexerEnv(t)
	t.Setenv("INDEXER_WORKERS", "0")
	t.Setenv("INDEXER_CHUNK_SIZE", "0")
	t.Setenv("INDEXER_RPC_TIMEOUT", "0s")
	t.Setenv("INDEXER_LOG_LEVEL", "")
	zeros, err := LoadUnvalidated("")
	require.NoError(t, err)

	var out strings.Builder
	out.WriteString("# every variable set\n")
	out.Write(marshalConfig(t, all))
	out.WriteString("# zero values reapplied by SetDefaults\n")
	out.Write(marshalConfig(t, zeros))
	checkGolden(t, "load-unvalidated.golden", []byte(out.String()))
}
