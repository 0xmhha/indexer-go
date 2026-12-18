package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// offsetProbe is one request carrying offset over, plus how a refusal looks.
type offsetProbe struct {
	name   string
	method string
	path   string
	body   string
	// refused reports whether the response is the offset refusal.
	refused func(t *testing.T, w *httptest.ResponseRecorder) bool
}

func graphqlRefused(t *testing.T, w *httptest.ResponseRecorder) bool {
	return strings.Contains(w.Body.String(), "OFFSET_TOO_LARGE")
}

func rpcRefused(t *testing.T, w *httptest.ResponseRecorder) bool {
	var resp struct {
		Error *struct {
			Code int         `json:"code"`
			Data interface{} `json:"data"`
		} `json:"error"`
	}
	if json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Error == nil {
		return false
	}
	return resp.Error.Code == -32602 && strings.Contains(w.Body.String(), "OFFSET_TOO_LARGE")
}

func restRefused(t *testing.T, w *httptest.ResponseRecorder) bool {
	return w.Code == http.StatusBadRequest && strings.Contains(w.Body.String(), "offset")
}

func probes(prefix string, offset string) []offsetProbe {
	gql := `{"query":"{ blocks(pagination: {limit: 1, offset: ` + offset + `}) { nodes { number } } }"}`
	rpc := `{"jsonrpc":"2.0","id":1,"method":"getBalanceHistory","params":{"address":"0x456","fromBlock":0,"toBlock":1,"offset":` + offset + `}}`
	return []offsetProbe{
		{"graphql", http.MethodPost, prefix + "/graphql", gql, graphqlRefused},
		{"rpc", http.MethodPost, prefix + "/rpc", rpc, rpcRefused},
		{"rest", http.MethodGet, prefix + "/v1/blocks?offset=" + offset, "", restRefused},
	}
}

func do(s *Server, p offsetProbe) *httptest.ResponseRecorder {
	req := httptest.NewRequest(p.method, p.path, strings.NewReader(p.body))
	if p.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, req)
	return w
}

func offsetServers(t *testing.T, cfg *Config) map[string]*Server {
	t.Helper()
	single, err := NewServer(cfg, zap.NewNop(), &mockStorage{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = single.Stop(t.Context()) })

	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)
	multi, err := NewServerWithOptions(cfg, zap.NewNop(), nil, &ServerOptions{Chains: oneChain{store: &mockStorage{}, bus: bus}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = multi.Stop(t.Context()) })
	return map[string]*Server{"single chain": single, "chain route": multi}
}

// TestServerRefusesOffsetOverMaxOffset: Config.MaxOffset reaches GraphQL,
// JSON-RPC and REST on the single-chain server and under /chains/{id}/, so a
// wiring line that is dropped fails here.
func TestServerRefusesOffsetOverMaxOffset(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxOffset = 5
	for name, s := range offsetServers(t, cfg) {
		prefix := ""
		if name == "chain route" {
			prefix = "/chains/a"
		}
		for _, p := range probes(prefix, "6") {
			t.Run(name+" "+p.name, func(t *testing.T) {
				w := do(s, p)
				assert.True(t, p.refused(t, w), "offset 6 over a cap of 5 was served: %d %s", w.Code, w.Body.String())
			})
		}
	}
}

// TestServerOffsetCapFailsClosed: a zero MaxOffset means the default cap, so
// a missing setting never turns the cap off; a negative value does.
func TestServerOffsetCapFailsClosed(t *testing.T) {
	over := "10001" // one above constants.DefaultMaxOffset
	require.Equal(t, 10000, constants.DefaultMaxOffset)

	zero := DefaultConfig()
	zero.MaxOffset = 0
	for name, s := range offsetServers(t, zero) {
		prefix := ""
		if name == "chain route" {
			prefix = "/chains/a"
		}
		for _, p := range probes(prefix, over) {
			t.Run("zero "+name+" "+p.name, func(t *testing.T) {
				w := do(s, p)
				assert.True(t, p.refused(t, w), "a zero MaxOffset left the cap off: %d %s", w.Code, w.Body.String())
			})
		}
	}

	off := DefaultConfig()
	off.MaxOffset = -1
	for name, s := range offsetServers(t, off) {
		prefix := ""
		if name == "chain route" {
			prefix = "/chains/a"
		}
		for _, p := range probes(prefix, over) {
			t.Run("negative "+name+" "+p.name, func(t *testing.T) {
				w := do(s, p)
				assert.False(t, p.refused(t, w), "a negative MaxOffset must turn the cap off")
			})
		}
	}
}
