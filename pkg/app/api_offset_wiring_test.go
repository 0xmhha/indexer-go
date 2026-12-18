package app

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// TestAPIMaxOffsetIsWiredFromConfig: api.max_offset from the configuration
// reaches the API server of an App (GraphQL, JSON-RPC and REST).
func TestAPIMaxOffsetIsWiredFromConfig(t *testing.T) {
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.MaxOffset = 5
		cfg.API.EnableREST = true
	})
	send := func(method, path, body string) (int, string) {
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		require.NoError(t, err)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(b)
	}
	gql := func(offset string) string {
		return `{"query":"{ blocks(pagination: {limit: 1, offset: ` + offset + `}) { nodes { number } } }"}`
	}
	rpc := func(offset string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"getBalanceHistory","params":{"address":"0x0000000000000000000000000000000000000001","fromBlock":0,"toBlock":1,"offset":` + offset + `}}`
	}

	_, body := send(http.MethodPost, "/graphql", gql("6"))
	assert.Contains(t, body, "OFFSET_TOO_LARGE")
	_, body = send(http.MethodPost, "/graphql", gql("5"))
	assert.NotContains(t, body, "OFFSET_TOO_LARGE", "the cap itself is served")

	_, body = send(http.MethodPost, "/rpc", rpc("6"))
	assert.Contains(t, body, "OFFSET_TOO_LARGE")
	_, body = send(http.MethodPost, "/rpc", rpc("5"))
	assert.NotContains(t, body, "OFFSET_TOO_LARGE")

	code, body := send(http.MethodGet, "/v1/blocks?offset=6", "")
	assert.Equal(t, http.StatusBadRequest, code, body)
	code, body = send(http.MethodGet, "/v1/blocks?offset=5", "")
	assert.Equal(t, http.StatusOK, code, body)
}
