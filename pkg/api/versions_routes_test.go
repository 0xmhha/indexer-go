package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// versionPrefixes are a single-chain server's root and one chain of a
// multi-chain server.
func versionPrefixes(t *testing.T, mutate ...func(*Config)) map[string]*Server {
	t.Helper()
	chains := newAsmChains(map[string]port.QueryStore{"a": &asmStore{height: 7}})
	return map[string]*Server{
		"":          asmServer(t, asmConfig(mutate...), &asmStore{height: 7}, nil),
		"/chains/a": asmServer(t, asmConfig(mutate...), nil, &ServerOptions{Chains: chains}),
	}
}

// /rpc/v1 answers the bytes /rpc answers.
func TestV1PathAnswersAsRPC(t *testing.T) {
	bodies := []string{
		`{"jsonrpc":"2.0","id":1,"method":"getLatestHeight"}`,
		`{"jsonrpc":"2.0","method":"getLatestHeight"}`,
		`{"jsonrpc":"2.0","id":"x","method":"nope"}`,
		`{"jsonrpc":"2.0","id":1,"method":"getBlock","params":{"number":"z"}}`,
		`{"jsonrpc":"2.0","id":1,"method":"notification_getSettings"}`,
		`{"jsonrpc":"2.0","id":1,"method":"rpc.discover"}`,
		`[{"jsonrpc":"2.0","id":1,"method":"getLatestHeight"},{"jsonrpc":"2.0","method":"nope"},{}]`,
		`[]`, `5`, `{`, ``,
	}
	for prefix, s := range versionPrefixes(t) {
		for _, body := range bodies {
			want := asmDo(s, http.MethodPost, prefix+"/rpc", body)
			got := asmDo(s, http.MethodPost, prefix+"/rpc/v1", body)
			assert.Equal(t, want.Code, got.Code, "%s %s", prefix, body)
			assert.Equal(t, want.Body.String(), got.Body.String(), "%s %s", prefix, body)
			assert.Equal(t, want.Header(), got.Header(), "%s %s", prefix, body)
		}
		assert.Equal(t, http.StatusNotFound, asmDo(s, http.MethodGet, prefix+"/rpc/v1/openrpc.json", "").Code)
	}
}

func TestV2PathIsServed(t *testing.T) {
	for prefix, s := range versionPrefixes(t) {
		w := asmDo(s, http.MethodPost, prefix+"/rpc/v2", `{"jsonrpc":"2.0","id":1,"method":"getLatestHeight"}`)
		require.Equal(t, http.StatusOK, w.Code, prefix)
		assert.Contains(t, w.Body.String(), `"code":-32601`)
		for _, header := range []string{"Deprecation", "Sunset", "X-Protocol-Version"} {
			assert.Empty(t, w.Header().Get(header), header)
		}
		doc := asmDo(s, http.MethodGet, prefix+"/rpc/v2/openrpc.json", "")
		require.Equal(t, http.StatusOK, doc.Code, prefix)
		assert.Contains(t, doc.Body.String(), `"version":"2.0.0"`)
		assert.JSONEq(t, doc.Body.String(), string(discovered(t, s, prefix+"/rpc/v2")))
	}
}

func TestVersionPathsFollowJSONRPC(t *testing.T) {
	for name, mutate := range map[string]func(*Config){
		"JSON-RPC off":       func(c *Config) { c.EnableJSONRPC = false },
		"declared data only": func(c *Config) { c.DeclaredOnly = true },
		"health only":        func(c *Config) { c.HealthOnly = true },
	} {
		for prefix, s := range versionPrefixes(t, mutate) {
			for _, path := range []string{"/rpc/v1", "/rpc/v2"} {
				assert.Equal(t, http.StatusNotFound, asmDo(s, http.MethodPost, prefix+path, "{}").Code, name)
			}
			assert.Equal(t, http.StatusNotFound, asmDo(s, http.MethodGet, prefix+"/rpc/v2/openrpc.json", "").Code, name)
		}
	}
}

func TestVersionPathsNeedTheKeyAndPayTheRateLimit(t *testing.T) {
	const body = `{"jsonrpc":"2.0","id":1,"method":"rpc.discover"}`
	keyed := versionPrefixes(t, func(c *Config) {
		c.EnableAPIKeyAuth, c.APIKeys = true, map[string]string{asmKey: "assembly"}
	})
	limited := func() map[string]*Server {
		return versionPrefixes(t, func(c *Config) { c.EnableRateLimit, c.RateLimitPerSecond, c.RateLimitBurst = true, 0.001, 2 })
	}
	for _, path := range []string{"/rpc/v1", "/rpc/v2"} {
		for prefix, s := range keyed {
			assert.Equal(t, http.StatusUnauthorized, asmDo(s, http.MethodPost, prefix+path, body).Code, prefix+path)
			assert.Equal(t, http.StatusOK, asmDo(s, http.MethodPost, prefix+path, body, "X-API-Key", asmKey).Code, prefix+path)
		}
		for prefix, s := range limited() {
			batch := "[" + body + "," + body + "," + body + "]"
			assert.Equal(t, http.StatusTooManyRequests, asmDo(s, http.MethodPost, prefix+path, batch).Code, "a batch of 3")
			assert.Equal(t, http.StatusOK, asmDo(s, http.MethodPost, prefix+path, body).Code)
			assert.Equal(t, http.StatusTooManyRequests, asmDo(s, http.MethodPost, prefix+path, body).Code)
		}
	}
	for prefix, s := range keyed {
		assert.Equal(t, http.StatusUnauthorized, asmDo(s, http.MethodGet, prefix+"/rpc/v2/openrpc.json", "").Code, prefix)
	}
}

// One handler serves every version, so a filter is not lost on the way. The
// filter methods are on version 1 only for now.
func TestAFilterIsKeptAcrossVersionPaths(t *testing.T) {
	for prefix, s := range versionPrefixes(t) {
		made := asmDo(s, http.MethodPost, prefix+"/rpc", `{"jsonrpc":"2.0","id":1,"method":"eth_newBlockFilter","params":[]}`)
		_, id, found := strings.Cut(made.Body.String(), `"result":"`)
		require.True(t, found, made.Body.String())
		id, _, _ = strings.Cut(id, `"`)
		removed := asmDo(s, http.MethodPost, prefix+"/rpc/v1",
			`{"jsonrpc":"2.0","id":2,"method":"eth_uninstallFilter","params":["`+id+`"]}`)
		assert.Contains(t, removed.Body.String(), `"result":true`, prefix)
	}
}

func TestJSONRPCPathIsValidated(t *testing.T) {
	served := func(path string, mutate ...func(*Config)) error {
		cfg := asmConfig(mutate...)
		cfg.JSONRPCPath = path
		return cfg.Validate()
	}
	for _, path := range []string{"/rpc", "/rpc/", "/a/b", "/rest", "/graphql/rpc"} {
		assert.NoError(t, served(path), path)
	}
	for _, path := range []string{"", "rpc", "/", "//", "/health", "/version", "/metrics", "/subscribers",
		"/openrpc.json", "/api", "/graphql", "/graphql/", "/graphql/ws", "/playground", "/v1", "/v1/rpc",
		"/chains", "/chains/a/rpc", SubscriptionStreamPath, TicketPath} {
		assert.Error(t, served(path), "%q", path)
	}
	// A version path collides too.
	assert.Error(t, served("/rpc", func(c *Config) { c.GraphQLPath = "/rpc/v2" }))
	assert.Error(t, served("/rpc", func(c *Config) { c.GraphQLPlaygroundPath = "/rpc/v2/openrpc.json" }))
	assert.Error(t, served("/rpc", func(c *Config) { c.RESTPath = "/rpc" }))
	assert.Error(t, served("/rpc", func(c *Config) { c.RESTPath = "/rpc/v1/" }))
	// So does a registered route, when its method is the same.
	for _, tt := range []struct {
		method, pattern string
		refused         bool
	}{
		{http.MethodPost, "/rpc/v2", true},
		{http.MethodPost, "/rpc/v1", true},
		{http.MethodGet, "/rpc/v2/openrpc.json", true},
		{http.MethodGet, "/rpc/v2", false},
	} {
		func() {
			route := Route{Method: tt.method, Pattern: tt.pattern}
			RegisterRoute(route)
			defer func() {
				routeMu.Lock()
				defer routeMu.Unlock()
				delete(routes, route.key())
			}()
			assert.Equal(t, tt.refused, served("/rpc") != nil, "%s %s", tt.method, tt.pattern)
		}()
	}
	// What is not served takes no path.
	assert.NoError(t, served("/graphql", func(c *Config) { c.EnableGraphQL = false }))
	assert.NoError(t, served("/v1/rpc", func(c *Config) { c.EnableREST = false }))
	for _, off := range []func(*Config){
		func(c *Config) { c.EnableJSONRPC = false },
		func(c *Config) { c.DeclaredOnly = true },
		func(c *Config) { c.HealthOnly = true },
	} {
		assert.NoError(t, served("", off))
	}

	s := asmServer(t, asmConfig(func(c *Config) { c.JSONRPCPath = "/node/" }), &asmStore{height: 7}, nil)
	for _, path := range []string{"/node", "/node/v1", "/node/v2"} {
		w := asmDo(s, http.MethodPost, path, `{"jsonrpc":"2.0","id":1,"method":"rpc.discover"}`)
		assert.Equal(t, http.StatusOK, w.Code, path)
	}
	assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/node/v2/openrpc.json", "").Code)
}
