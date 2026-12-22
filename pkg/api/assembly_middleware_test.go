package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const asmOrigin = "https://app.example"

func asmHeaderNames(w *httptest.ResponseRecorder) []string {
	names := make([]string, 0, len(w.Header()))
	for name := range w.Header() {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

var asmCORSHeaders = []string{
	"Access-Control-Allow-Headers", "Access-Control-Allow-Methods", "Access-Control-Allow-Origin", "Access-Control-Max-Age",
}

// TestAssemblyRateLimitOrder: the rate limit runs before CORS and before the
// API key check. Preflights and unauthenticated requests use the allowance,
// and a 429 carries no CORS headers, so a browser cannot read it.
func TestAssemblyRateLimitOrder(t *testing.T) {
	cfg := asmConfig(func(c *Config) {
		c.EnableRateLimit, c.RateLimitPerSecond, c.RateLimitBurst = true, 0.001, 2
		c.EnableAPIKeyAuth, c.APIKeys = true, map[string]string{asmKey: "owner"}
	})
	s := asmServer(t, cfg, &asmStore{}, nil)
	origin := []string{"Origin", asmOrigin}

	preflight := asmDo(s, http.MethodOptions, "/graphql", "", origin...)
	assert.Equal(t, http.StatusOK, preflight.Code)
	assert.Equal(t, asmCORSHeaders, asmHeaderNames(preflight))

	refused := asmDo(s, http.MethodPost, "/graphql", `{}`, origin...)
	assert.Equal(t, http.StatusUnauthorized, refused.Code)

	for _, method := range []string{http.MethodPost, http.MethodOptions} {
		limited := asmDo(s, method, "/graphql", "", "Origin", asmOrigin, "X-API-Key", asmKey)
		assert.Equal(t, http.StatusTooManyRequests, limited.Code, method)
		assert.Equal(t, []string{"Content-Type", "Retry-After"}, asmHeaderNames(limited), method)
	}
}

// TestAssemblyPanic: a panicking handler answers 500 with an empty body and
// keeps the CORS headers, in both modes.
func TestAssemblyPanic(t *testing.T) {
	asmRoutes(t, Route{Method: http.MethodPost, Pattern: "/panics", Handler: func(port.QueryStore, *zap.Logger) http.Handler {
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("test panic") })
	}})
	single := asmServer(t, asmConfig(), &asmStore{}, nil)
	multi := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})})
	for s, path := range map[*Server]string{single: "/panics", multi: "/chains/a/panics"} {
		w := asmDo(s, http.MethodPost, path, "", "Origin", asmOrigin)
		assert.Equal(t, http.StatusInternalServerError, w.Code, path)
		assert.Empty(t, w.Body.String(), path)
		assert.Equal(t, asmCORSHeaders, asmHeaderNames(w), path)
	}
}

// TestAssemblyHeadersAndKeys: the headers of a plain answer, and which paths
// need a key.
func TestAssemblyHeadersAndKeys(t *testing.T) {
	open := asmServer(t, asmConfig(), &asmStore{}, nil)
	w := asmDo(open, http.MethodGet, "/health", "", "Origin", asmOrigin)
	assert.Equal(t, append(slices.Clone(asmCORSHeaders), "Content-Type"), asmHeaderNames(w))
	assert.Equal(t, []string{"Content-Type"}, asmHeaderNames(asmDo(open, http.MethodGet, "/health", "")))

	noCORS := asmServer(t, asmConfig(func(c *Config) { c.EnableCORS = false }), &asmStore{}, nil)
	assert.Equal(t, []string{"Content-Type"}, asmHeaderNames(asmDo(noCORS, http.MethodGet, "/health", "", "Origin", asmOrigin)))
	assert.Equal(t, http.StatusMethodNotAllowed, asmDo(noCORS, http.MethodOptions, "/health", "").Code)

	keys := map[string]string{asmKey: "owner"}
	auth := asmServer(t, asmConfig(func(c *Config) { c.EnableAPIKeyAuth, c.APIKeys = true, keys }), &asmStore{}, nil)
	for _, path := range []string{"/health", "/version", "/metrics"} {
		assert.Equal(t, http.StatusOK, asmDo(auth, http.MethodGet, path, "").Code, path)
	}
	for _, path := range []string{"/subscribers", "/ws", "/playground", "/graphql/ws", "/v1/blocks", "/api", "/nothing"} {
		assert.Equal(t, http.StatusUnauthorized, asmDo(auth, http.MethodGet, path, "").Code, path)
	}

	identify := asmServer(t, asmConfig(func(c *Config) { c.APIKeys = keys }), &asmStore{}, nil)
	assert.Equal(t, http.StatusOK, asmDo(identify, http.MethodGet, "/playground", "").Code)
	assert.Equal(t, http.StatusUnauthorized, asmDo(identify, http.MethodGet, "/health", "", "X-API-Key", "wrong").Code)
}

// failingSnapshots refuses every read snapshot.
type failingSnapshots struct{ asmStore }

func (*failingSnapshots) ReadSnapshot(context.Context, func(context.Context) error) error {
	return errors.New("rewinding")
}

// TestAssemblyRouteSnapshot: a registered GET route reads in a snapshot of
// its chain's store in both modes; a POST route and a streaming route do not.
func TestAssemblyRouteSnapshot(t *testing.T) {
	streaming := asmEchoRoute(http.MethodGet, "/streams", nil)
	streaming.Streaming = true
	asmRoutes(t, asmEchoRoute(http.MethodGet, "/ext", nil), asmEchoRoute(http.MethodPost, "/ext", nil), streaming)
	single := asmServer(t, asmConfig(), &failingSnapshots{}, nil)
	multi := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &failingSnapshots{}})})
	for s, prefix := range map[*Server]string{single: "", multi: "/chains/a"} {
		w := asmDo(s, http.MethodGet, prefix+"/ext", "")
		assert.Equal(t, http.StatusServiceUnavailable, w.Code, prefix)
		assert.Equal(t, "1", w.Header().Get("Retry-After"), prefix)
		assert.Equal(t, http.StatusOK, asmDo(s, http.MethodPost, prefix+"/ext", "").Code, prefix)
		assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, prefix+"/streams", "").Code, prefix)
	}
}
