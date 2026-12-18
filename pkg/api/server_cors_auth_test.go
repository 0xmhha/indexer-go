package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// With api key auth on, a browser's preflight (which cannot carry the key)
// is answered by CORS; every other request still needs the key.
func TestCORSPreflightIsAnsweredBeforeAPIKeyAuth(t *testing.T) {
	cfg := DefaultConfig()
	cfg.EnableGraphQL = true
	cfg.EnableAPIKeyAuth = true
	cfg.EnableCORS = true
	cfg.AllowedOrigins = []string{"https://app.example"}
	cfg.APIKeys = map[string]string{"cors-key-0123456789abcdef0123": "web"}
	s, err := NewServerWithOptions(cfg, zap.NewNop(), &mockStorage{}, nil)
	require.NoError(t, err)
	web := httptest.NewServer(s.Router())
	defer web.Close()

	do := func(method, key string) *http.Response {
		req, _ := http.NewRequest(method, web.URL+"/graphql", strings.NewReader(`{"query":"{latestHeight}"}`))
		req.Header.Set("Origin", "https://app.example")
		req.Header.Set("Content-Type", "application/json")
		if method == http.MethodOptions {
			req.Header.Set("Access-Control-Request-Method", "POST")
		}
		if key != "" {
			req.Header.Set("X-API-Key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		return resp
	}

	pre := do(http.MethodOptions, "")
	assert.Equal(t, http.StatusOK, pre.StatusCode)
	assert.Equal(t, "https://app.example", pre.Header.Get("Access-Control-Allow-Origin"))
	assert.NotEmpty(t, pre.Header.Get("Access-Control-Allow-Headers"))

	post := do(http.MethodPost, "")
	assert.Equal(t, http.StatusUnauthorized, post.StatusCode, "a request without a key is still refused")
	assert.Equal(t, "https://app.example", post.Header.Get("Access-Control-Allow-Origin"), "the browser can read the refusal")

	assert.NotEqual(t, http.StatusUnauthorized, do(http.MethodPost, "cors-key-0123456789abcdef0123").StatusCode)
}
