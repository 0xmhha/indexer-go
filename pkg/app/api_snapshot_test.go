package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/stream"
)

// API snapshots, built with the production wiring of this binary (chain
// packages register their API extensions when linked in).
const (
	schemaSnapshot     = "testdata/api/graphql-schema.txt"
	schemaSnapshotFull = "testdata/api/graphql-schema-full.txt"
	methodsSnapshot    = "testdata/api/jsonrpc-methods.txt"
)

const introspection = `{ __schema {
  queryType { name } mutationType { name } subscriptionType { name }
  types { name kind
    fields(includeDeprecated: true) { name args { name type { ...T } } type { ...T } }
    inputFields { name type { ...T } }
    enumValues(includeDeprecated: true) { name }
  }
} }
fragment T on __Type { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name } } } } }`

func typeRef(t map[string]any) string {
	if t == nil {
		return "?"
	}
	switch t["kind"] {
	case "NON_NULL":
		return typeRef(asMap(t["ofType"])) + "!"
	case "LIST":
		return "[" + typeRef(asMap(t["ofType"])) + "]"
	}
	return fmt.Sprint(t["name"])
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// TestSchemaSnapshot pins the GraphQL schema (types, fields, arguments,
// input fields, enum values) served by NewHandler, so moving code between
// packages cannot change the API unnoticed. Regenerate with -update when a
// change is intended.
func TestSchemaSnapshot(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	h, err := graphql.NewHandler(st, zap.NewNop())
	require.NoError(t, err)
	checkSchemaSnapshot(t, h, schemaSnapshot)
}

// schemaOnlyNotifications and schemaOnlyOutbox are enough for the schema
// builder to attach the optional modules: it stores them and never calls them.
type schemaOnlyNotifications struct{ notifications.Service }

type schemaOnlyOutbox struct{ stream.Outbox }

// TestSchemaSnapshotFullOptions pins the schema served with every optional
// service wired (RPC proxy, notifications, dynamic contracts, change stream),
// which TestSchemaSnapshot leaves out. Regenerate with -update when a change
// is intended.
func TestSchemaSnapshotFullOptions(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	h, err := graphql.NewHandlerWithOptions(st, zap.NewNop(), &graphql.HandlerOptions{
		RPCProxy:                    &rpcproxy.Proxy{},
		NotificationService:         schemaOnlyNotifications{},
		ContractRegistrationService: &events.ContractRegistrationService{},
		Stream:                      schemaOnlyOutbox{},
	})
	require.NoError(t, err)
	checkSchemaSnapshot(t, h, schemaSnapshotFull)
}

// checkSchemaSnapshot serializes the schema h serves and compares it with the
// snapshot file, or rewrites the file under -update.
func checkSchemaSnapshot(t *testing.T, h *graphql.Handler, path string) {
	t.Helper()
	res := h.ExecuteQuery(introspection, nil)
	require.Empty(t, res.Errors)
	schema := asMap(asMap(res.Data)["__schema"])

	var lines []string
	for _, root := range []string{"queryType", "mutationType", "subscriptionType"} {
		if r := asMap(schema[root]); r != nil {
			lines = append(lines, fmt.Sprintf("schema %s: %v", root, r["name"]))
		}
	}
	for _, ty := range asList(schema["types"]) {
		tm := asMap(ty)
		name := fmt.Sprint(tm["name"])
		if strings.HasPrefix(name, "__") {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s", tm["kind"], name))
		for _, f := range asList(tm["fields"]) {
			fm := asMap(f)
			var args []string
			for _, a := range asList(fm["args"]) {
				am := asMap(a)
				args = append(args, fmt.Sprintf("%v: %s", am["name"], typeRef(asMap(am["type"]))))
			}
			sort.Strings(args) // graphql-go keeps arguments in a map
			lines = append(lines, fmt.Sprintf("%s.%v(%s): %s", name, fm["name"], strings.Join(args, ", "), typeRef(asMap(fm["type"]))))
		}
		for _, f := range asList(tm["inputFields"]) {
			fm := asMap(f)
			lines = append(lines, fmt.Sprintf("%s.%v: %s", name, fm["name"], typeRef(asMap(fm["type"]))))
		}
		for _, e := range asList(tm["enumValues"]) {
			lines = append(lines, fmt.Sprintf("%s = %v", name, asMap(e)["name"]))
		}
	}
	sort.Strings(lines)
	got := strings.Join(lines, "\n") + "\n"

	if *updateGolden {
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing snapshot; run with -update")
	require.Equal(t, string(want), got)
}

// TestMethodsStayServed compares testdata/api/jsonrpc-methods.txt with the
// methods this binary's JSON-RPC server registers, and calls each listed one
// over HTTP: none may answer "method not found", so a registry entry that the
// dispatcher does not reach cannot hide behind the comparison. Regenerate with
// -update when a change is intended.
func TestMethodsStayServed(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	srv := jsonrpc.NewServer(st, zap.NewNop())
	t.Cleanup(srv.Close)

	served := srv.MethodNames()
	require.NotEmpty(t, served)
	// The file ignores case, so that getBlockCount stays next to getBlock.
	slices.SortStableFunc(served, func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	if *updateGolden {
		require.NoError(t, os.WriteFile(methodsSnapshot, []byte(strings.Join(served, "\n")+"\n"), 0o644))
	}
	data, err := os.ReadFile(methodsSnapshot)
	require.NoError(t, err, "missing snapshot; run with -update")
	listed := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")

	assert.Empty(t, namesNotIn(served, listed), "served but not listed; run with -update")
	assert.Empty(t, namesNotIn(listed, served), "listed but not served")
	assert.Equal(t, served, listed, "the file lists each method once, sorted; run with -update")

	// The key holds the notification scope: without it every notification_
	// name, served or not, is refused before "method not found".
	const key = "method-list-test"
	identify := middleware.APIKeyIdentifyScoped(map[string]string{key: key},
		map[string][]middleware.Scope{key: {middleware.ScopeNotifyWrite}}, zap.NewNop())
	web := httptest.NewServer(identify(srv))
	t.Cleanup(web.Close)
	for _, method := range listed {
		for _, params := range []string{"{}", "[]"} {
			code := callErrorCode(t, web, key, method, params)
			assert.NotEqual(t, jsonrpc.MethodNotFound, code, "%q is listed but answers method not found", method)
		}
	}
}

// namesNotIn returns the names that other does not contain.
func namesNotIn(names, other []string) []string {
	var missing []string
	for _, name := range names {
		if !slices.Contains(other, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// callErrorCode posts one request and returns the error code of the answer, 0
// for a result.
func callErrorCode(t *testing.T, web *httptest.Server, key, method, params string) int {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": json.RawMessage(params)})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, web.URL, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set(middleware.APIKeyHeader, key)
	resp, err := web.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var answer jsonrpc.Response
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&answer))
	if answer.Error == nil {
		return 0
	}
	return answer.Error.Code
}
