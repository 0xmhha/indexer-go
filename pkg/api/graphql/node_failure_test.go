package graphql

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/rpcpool"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

const (
	nodeAddressArg = `"0x0000000000000000000000000000000000000001"`
	nodeHashArg    = `"0x0000000000000000000000000000000000000000000000000000000000000002"`
	nodeABIArg     = `"[{\"type\":\"function\",\"name\":\"name\",\"inputs\":[],\"outputs\":[{\"type\":\"string\"}],\"stateMutability\":\"view\"}]"`
	nodeFailure    = "the node could not be read, retry later"
)

// nodeFields are the fields that read the node, each under an alias.
var nodeFields = []string{
	"a: contractCall(address: " + nodeAddressArg + `, method: "name", abi: ` + nodeABIArg + ") { rawResult }",
	"b: transactionStatus(txHash: " + nodeHashArg + ") { status }",
	"c: internalTransactionsRPC(txHash: " + nodeHashArg + ") { totalCount }",
	"d: liveBalance(address: " + nodeAddressArg + ") { balance }",
}

const nodeOverviewField = "e: addressOverview(address: " + nodeAddressArg + ") { isContract currentBalance nonce }"

// nodeHandler serves GraphQL over a proxy whose node is at endpoint,
// reached directly or through the endpoint pool.
func nodeHandler(t *testing.T, endpoint string, pooled bool, config *rpcproxy.Config) (*Handler, *observer.ObservedLogs) {
	t.Helper()
	var client *rpc.Client
	var err error
	if pooled {
		pool, perr := rpcpool.New(rpcpool.Config{Endpoints: []string{endpoint}})
		require.NoError(t, perr)
		t.Cleanup(pool.Close)
		client, err = rpc.DialOptions(context.Background(), pool.Primary(), rpc.WithHTTPClient(&http.Client{Transport: pool}))
	} else {
		client, err = rpc.DialContext(context.Background(), endpoint)
	}
	require.NoError(t, err)
	t.Cleanup(client.Close)

	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	core, logs := observer.New(zap.DebugLevel)
	logger := zap.New(core)
	proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, store, config, logger)
	t.Cleanup(func() { _ = proxy.Stop() })
	handler, err := NewHandlerWithOptions(store, logger, &HandlerOptions{RPCProxy: proxy})
	require.NoError(t, err)
	return handler, logs
}

func nodeConfig() *rpcproxy.Config {
	config := rpcproxy.DefaultConfig()
	config.CircuitBreaker.MaxFailures = 1000
	return config
}

func serveNodeQuery(t *testing.T, handler *Handler, method, query string) string {
	t.Helper()
	var req *http.Request
	if method == http.MethodGet {
		req = httptest.NewRequest(method, "/graphql?query="+url.QueryEscape(query), nil)
	} else {
		body, err := json.Marshal(map[string]string{"query": query})
		require.NoError(t, err)
		req = httptest.NewRequest(method, "/graphql", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

func refusingAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	return address
}

func statusAddress(t *testing.T, status int) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("placeholder-body"))
	}))
	t.Cleanup(server.Close)
	return server.Listener.Addr().String()
}

// TestNodeFailuresAnswerFixedMessage: a node that cannot be read answers a
// fixed message, and logs keep the node URL's scheme and host only.
func TestNodeFailuresAnswerFixedMessage(t *testing.T) {
	nodes := map[string]func(*testing.T) string{
		"refused":  refusingAddress,
		"http 500": func(t *testing.T) string { return statusAddress(t, http.StatusInternalServerError) },
		"http 429": func(t *testing.T) string { return statusAddress(t, http.StatusTooManyRequests) },
	}
	for name, start := range nodes {
		for _, pooled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s pooled=%t", name, pooled), func(t *testing.T) {
				host := start(t)
				endpoint := "http://placeholder-user:placeholder-pass@" + host + "/placeholder-path?placeholder-query=1"
				handler, logs := nodeHandler(t, endpoint, pooled, nodeConfig())
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					for _, field := range nodeFields {
						response := serveNodeQuery(t, handler, method, "{ "+field+" }")
						assert.Contains(t, response, nodeFailure, field)
						assert.NotContains(t, response, "placeholder", field)
						assert.NotContains(t, response, host, field)
					}
					all := "{ " + strings.Join(append(append([]string{}, nodeFields...), nodeOverviewField), " ") + " }"
					response := serveNodeQuery(t, handler, method, all)
					assert.NotContains(t, response, "placeholder")
					assert.NotContains(t, response, host)
				}
				require.NotZero(t, logs.Len())
				for _, entry := range logs.All() {
					line := fmt.Sprint(entry.Message, entry.ContextMap())
					for _, part := range []string{"placeholder-user", "placeholder-pass", "placeholder-path", "placeholder-query"} {
						assert.NotContains(t, line, part)
					}
				}
			})
		}
	}
}

// TestNodeAnswersKeepTheirText: what the node answers and what the caller got
// wrong are served as before.
func TestNodeAnswersKeepTheirText(t *testing.T) {
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		answer := `"result":"0x10"`
		switch request.Method {
		case "eth_call":
			answer = `"error":{"code":3,"message":"execution reverted","data":"0x01"}`
		case "eth_getTransactionByHash":
			answer = `"result":null`
		case "debug_traceTransaction":
			answer = `"error":{"code":-32601,"message":"the method debug_traceTransaction does not exist"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,%s}`, request.ID, answer)
	}))
	t.Cleanup(node.Close)

	handler, _ := nodeHandler(t, node.URL, true, nodeConfig())
	call := func(method, abi, params string) string {
		return "{ a: contractCall(address: " + nodeAddressArg + `, method: "` + method + `", abi: ` + abi + params + ") { rawResult } }"
	}
	for query, want := range map[string]string{
		"{ " + nodeFields[0] + " }":                 `"message":"contract call failed: execution reverted"`,
		"{ " + nodeFields[1] + " }":                 `"b":{"status":"not_found"}`,
		"{ " + nodeFields[2] + " }":                 `"message":"failed to trace transaction: the method debug_traceTransaction does not exist"`,
		"{ " + nodeFields[3] + " }":                 `"d":{"balance":"16"}`,
		call("missing", nodeABIArg, ""):             `"message":"METHOD_NOT_FOUND: Method not found in ABI"`,
		call("name", `"not json"`, ""):              `"message":"failed to parse provided ABI: invalid character 'o' in literal null (expecting 'u')"`,
		call("name", nodeABIArg, `, params: "[1]"`): `"message":"failed to convert parameters: parameter count mismatch: expected 0, got 1"`,
	} {
		assert.Contains(t, serveNodeQuery(t, handler, http.MethodPost, query), want, query)
	}

	limited := nodeConfig()
	limited.RateLimit.RequestsPerSecond, limited.RateLimit.BurstSize = 0, 0
	handler, _ = nodeHandler(t, node.URL, true, limited)
	assert.Contains(t, serveNodeQuery(t, handler, http.MethodPost, "{ "+nodeFields[3]+" }"),
		`"message":"failed to get live balance: RATE_LIMITED: Request rate limited"`)

	open := nodeConfig()
	open.CircuitBreaker.MaxFailures = 1
	handler, _ = nodeHandler(t, "http://"+refusingAddress(t), true, open)
	serveNodeQuery(t, handler, http.MethodPost, "{ "+nodeFields[3]+" }")
	assert.Contains(t, serveNodeQuery(t, handler, http.MethodPost, "{ "+nodeFields[3]+" }"),
		`"message":"failed to get live balance: CIRCUIT_OPEN: Circuit breaker is open"`)
}
