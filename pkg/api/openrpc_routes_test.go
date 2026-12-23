package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const openRPCChainPath = "/chains/a/openrpc.json"

// discovered returns the result of rpc.discover at path.
func discovered(t *testing.T, s *Server, path string, headers ...string) json.RawMessage {
	t.Helper()
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	body := asmRPC(s, path, "rpc.discover", headers...)
	require.NoError(t, json.Unmarshal([]byte(body), &resp), body)
	require.Empty(t, string(resp.Error))
	return resp.Result
}

func TestOpenRPCDocumentIsServed(t *testing.T) {
	s := asmServer(t, asmConfig(), &asmStore{}, nil)

	w := asmDo(s, http.MethodGet, "/openrpc.json", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	var doc struct {
		OpenRPC string `json:"openrpc"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
	assert.Equal(t, "1.3.2", doc.OpenRPC)
	assert.JSONEq(t, w.Body.String(), string(discovered(t, s, "/rpc")))

	etag := w.Header().Get("ETag")
	require.NotEmpty(t, etag)
	assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"))
	cached := asmDo(s, http.MethodGet, "/openrpc.json", "", "If-None-Match", etag)
	assert.Equal(t, http.StatusNotModified, cached.Code)
	assert.Empty(t, cached.Body.String())

	// A second server gives the same bytes.
	again := asmDo(asmServer(t, asmConfig(), &asmStore{}, nil), http.MethodGet, "/openrpc.json", "")
	assert.Equal(t, w.Body.String(), again.Body.String())
}

func TestOpenRPCDocumentOfEachChain(t *testing.T) {
	chains := newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})
	chains.listed = append(chains.listed, "stopped")
	s := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: chains})

	w := asmDo(s, http.MethodGet, openRPCChainPath, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, w.Body.String(), string(discovered(t, s, "/chains/a/rpc")))
	root := asmDo(asmServer(t, asmConfig(), &asmStore{}, nil), http.MethodGet, "/openrpc.json", "")
	assert.Equal(t, root.Body.String(), w.Body.String(), "a chain serves the same methods")
	assert.Equal(t, http.StatusNotFound, asmDo(s, http.MethodGet, "/chains/none/openrpc.json", "").Code)
	assert.Equal(t, http.StatusServiceUnavailable, asmDo(s, http.MethodGet, "/chains/stopped/openrpc.json", "").Code)
	assert.Equal(t, http.StatusNotFound, asmDo(s, http.MethodGet, "/openrpc.json", "").Code, "no root chain")
}

// The document is served exactly where and when /rpc is.
func TestOpenRPCDocumentFollowsJSONRPC(t *testing.T) {
	tests := []struct {
		name   string
		config func(*Config)
	}{
		{"JSON-RPC off", func(c *Config) { c.EnableJSONRPC = false }},
		{"declared data only", func(c *Config) { c.DeclaredOnly = true }},
		{"health only", func(c *Config) { c.HealthOnly = true }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := asmServer(t, asmConfig(tc.config), &asmStore{}, nil)
			assert.Equal(t, http.StatusNotFound, asmDo(s, http.MethodGet, "/openrpc.json", "").Code)

			chains := newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})
			multi := asmServer(t, asmConfig(tc.config), nil, &ServerOptions{Chains: chains})
			assert.Equal(t, http.StatusNotFound, asmDo(multi, http.MethodGet, openRPCChainPath, "").Code)
		})
	}
}

func TestOpenRPCDocumentNeedsTheKeyRPCNeeds(t *testing.T) {
	cfg := asmConfig(func(c *Config) {
		c.EnableAPIKeyAuth = true
		c.APIKeys = map[string]string{asmKey: "assembly"}
	})
	s := asmServer(t, cfg, &asmStore{}, nil)
	for _, key := range []string{"", "not-" + asmKey, asmKey} {
		rpc := asmDo(s, http.MethodPost, "/rpc", `{"jsonrpc":"2.0","id":1,"method":"rpc.discover"}`, "X-API-Key", key)
		doc := asmDo(s, http.MethodGet, "/openrpc.json", "", "X-API-Key", key)
		assert.Equal(t, rpc.Code, doc.Code, "key %q", key)
	}
	assert.Equal(t, http.StatusUnauthorized, asmDo(s, http.MethodGet, "/openrpc.json", "").Code)
}
