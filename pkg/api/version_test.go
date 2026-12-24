package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// getVersion answers GET path of s, decoded.
func getVersion(t *testing.T, s *Server, path string) (int, map[string]any, http.Header) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return rec.Code, body, rec.Header()
}

// versionServer is a server with its subscriptions and background work
// stopped at the end of the test.
func versionServer(t *testing.T, logger *zap.Logger, store port.QueryStore, opts *ServerOptions, mutate ...func(*Config)) *Server {
	t.Helper()
	cfg := DefaultConfig()
	for _, m := range mutate {
		m(cfg)
	}
	s, err := NewServerWithOptions(cfg, logger, store, opts)
	require.NoError(t, err)
	t.Cleanup(s.stopBackground)
	return s
}

func features(names ...string) func(context.Context) []string {
	return func(context.Context) []string { return append([]string{}, names...) }
}

// servedSchemaHash is the hash of the schema a handler with no options
// serves over the test store.
func servedSchemaHash(t *testing.T) string {
	t.Helper()
	h, err := graphql.NewHandler(&mockStorage{}, zap.NewNop())
	require.NoError(t, err)
	text, err := h.SchemaText()
	require.NoError(t, err)
	require.Contains(t, text, "schema queryType: Query\n")
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// TestVersion: /version names the build, the protocols, the served schema and
// the chain, and keeps the two keys it has always had.
func TestVersion(t *testing.T) {
	s := versionServer(t, zap.NewNop(), &mockStorage{}, &ServerOptions{
		Build: BuildInfo{Version: "v1.2.3", Commit: "abc1234"},
		Chain: ChainDescription{Profile: "evm", Features: features("address.index", "token.transfers")},
	})
	code, body, header := getVersion(t, s, "/version")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "application/json", header.Get("Content-Type"))
	assert.Equal(t, "no-store", header.Get("Cache-Control"))
	assert.Equal(t, map[string]any{
		"version":                "1.0.0",
		"name":                   "indexer-go",
		"buildVersion":           "v1.2.3",
		"gitCommit":              "abc1234",
		"protocolVersions":       []any{"v1", "v2"},
		"defaultProtocolVersion": "v1",
		"openrpcVersion":         "1.3.2",
		"graphqlSchemaHash":      servedSchemaHash(t),
		"chainProfile":           "evm",
		"enabledFeatures":        []any{"address.index", "token.transfers"},
	}, body)
}

// TestVersionLeavesOutWhatItDoesNotKnow: a key is absent when the process
// has nothing true to say for it; no enabled feature is an empty list.
func TestVersionLeavesOutWhatItDoesNotKnow(t *testing.T) {
	base := []string{"version", "name"}
	protocols := []string{"protocolVersions", "defaultProtocolVersion", "openrpcVersion"}
	keys := func(groups ...[]string) []string {
		var out []string
		for _, g := range groups {
			out = append(out, g...)
		}
		return out
	}
	for name, tc := range map[string]struct {
		mutate func(*Config)
		chain  ChainDescription
		want   []string
	}{
		"no build, no chain": {want: keys(base, protocols, []string{"graphqlSchemaHash"})},
		"no JSON-RPC": {
			mutate: func(c *Config) { c.EnableJSONRPC = false },
			want:   keys(base, []string{"graphqlSchemaHash"}),
		},
		"no GraphQL": {
			mutate: func(c *Config) { c.EnableGraphQL = false },
			want:   keys(base, protocols),
		},
		"declared data only": {
			mutate: func(c *Config) { c.DeclaredOnly = true },
			chain:  ChainDescription{Profile: "evm", Features: features("records")},
			want:   keys(base, []string{"chainProfile", "enabledFeatures"}),
		},
		"health only": {
			mutate: func(c *Config) { c.HealthOnly = true },
			chain:  ChainDescription{Profile: "evm", Features: features()},
			want:   keys(base, []string{"chainProfile", "enabledFeatures"}),
		},
		"features not known": {
			chain: ChainDescription{Features: func(context.Context) []string { return nil }},
			want:  keys(base, protocols, []string{"graphqlSchemaHash"}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			mutate := tc.mutate
			if mutate == nil {
				mutate = func(*Config) {}
			}
			s := versionServer(t, zap.NewNop(), &mockStorage{}, &ServerOptions{Chain: tc.chain}, mutate)
			code, body, _ := getVersion(t, s, "/version")
			assert.Equal(t, http.StatusOK, code)
			got := make([]string, 0, len(body))
			for k := range body {
				got = append(got, k)
			}
			// A declared-only schema holds the extensions alone: without any
			// linked in there is none to hash.
			if name == "declared data only" {
				got = slices.DeleteFunc(got, func(k string) bool { return k == "graphqlSchemaHash" })
			}
			assert.ElementsMatch(t, tc.want, got)
			if name == "health only" {
				assert.Equal(t, []any{}, body["enabledFeatures"], "no feature is an empty list")
			}
		})
	}
}

// describedChains are chains that describe themselves.
type describedChains struct {
	*asmChains
	descriptions map[string]ChainDescription
}

func (c describedChains) ChainDescription(id string) (ChainDescription, bool) {
	d, ok := c.descriptions[id]
	return d, ok
}

// TestChainVersion: in multichain mode the root names no chain, and each
// chain's /version names its own; unknown and stopped chains answer as the
// other chain routes do.
func TestChainVersion(t *testing.T) {
	chains := describedChains{
		asmChains: newAsmChains(map[string]port.QueryStore{"a": &mockStorage{}, "b": &mockStorage{}}),
		descriptions: map[string]ChainDescription{
			"a": {Profile: "evm", Features: features("address.index")},
			"b": {Profile: "stablenet", Features: features("stablenet.wbft")},
		},
	}
	chains.listed = append(chains.listed, "stopped") // registered, without a store
	s := versionServer(t, zap.NewNop(), nil, &ServerOptions{Chains: chains, Build: BuildInfo{Version: "v1.2.3"}})

	_, root, _ := getVersion(t, s, "/version")
	assert.Equal(t, "v1.2.3", root["buildVersion"])
	assert.Equal(t, []any{"v1", "v2"}, root["protocolVersions"])
	for _, key := range []string{"chainProfile", "enabledFeatures", "graphqlSchemaHash"} {
		assert.NotContains(t, root, key)
	}

	want := servedSchemaHash(t)
	for id, d := range chains.descriptions {
		code, body, header := getVersion(t, s, "/chains/"+id+"/version")
		assert.Equal(t, http.StatusOK, code, id)
		assert.Equal(t, "no-store", header.Get("Cache-Control"))
		assert.Equal(t, d.Profile, body["chainProfile"], id)
		names := d.Features(context.Background())
		assert.Equal(t, []any{names[0]}, body["enabledFeatures"], id)
		assert.Equal(t, "v1.2.3", body["buildVersion"])
		assert.Equal(t, want, body["graphqlSchemaHash"], "the same schema has the same hash")
	}

	code, body, _ := getVersion(t, s, "/chains/nope/version")
	assert.Equal(t, http.StatusNotFound, code)
	assert.Equal(t, map[string]any{"error": chainNotFoundMessage}, body)
	code, body, _ = getVersion(t, s, "/chains/stopped/version")
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Equal(t, map[string]any{"error": chainNotRunningMessage}, body)
}

// TestChainVersionWithoutGraphQL: a server with GraphQL off names no schema
// for its chains either.
func TestChainVersionWithoutGraphQL(t *testing.T) {
	chains := newAsmChains(map[string]port.QueryStore{"a": &mockStorage{}})
	s := versionServer(t, zap.NewNop(), nil, &ServerOptions{Chains: chains}, func(c *Config) { c.EnableGraphQL = false })
	code, body, _ := getVersion(t, s, "/chains/a/version")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, []any{"v1", "v2"}, body["protocolVersions"])
	assert.NotContains(t, body, "graphqlSchemaHash")
}

// BenchmarkSchemaHash is what building a chain's handlers pays for
// graphqlSchemaHash.
func BenchmarkSchemaHash(b *testing.B) {
	h, err := graphql.NewHandler(&mockStorage{}, zap.NewNop())
	require.NoError(b, err)
	b.ReportAllocs()
	for b.Loop() {
		if schemaHash(h, zap.NewNop()) == "" {
			b.Fatal("no hash")
		}
	}
}
