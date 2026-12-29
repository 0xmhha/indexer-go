package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/rpcproxy"
)

// A limit the server cannot answer within is reported, not refused.
func TestExecutionTimeAboveTheWriteTimeoutIsReported(t *testing.T) {
	for limit, reported := range map[time.Duration]int{0: 0, 12 * time.Second: 0, 15 * time.Second: 1, time.Minute: 1} {
		core, logs := observer.New(zap.WarnLevel)
		cfg := DefaultConfig()
		cfg.GraphQLMaxExecutionTime = limit
		_, err := NewServer(cfg, zap.New(core), &mockStorage{})
		require.NoError(t, err, limit)
		assert.Len(t, logs.FilterMessage(msgExecutionTimeAboveWriteTimeout).All(), reported, limit)
	}
}

func TestNegativeExecutionTimeIsRefused(t *testing.T) {
	cfg := DefaultConfig()
	cfg.GraphQLMaxExecutionTime = -time.Second
	require.ErrorContains(t, cfg.Validate(), "execution time")
}

func TestJSONRPCTimeAboveTheWriteTimeoutIsReported(t *testing.T) {
	for _, c := range []struct {
		limit    time.Duration
		edit     func(*Config)
		reported int
	}{
		{limit: 0}, {limit: 12 * time.Second}, {limit: 15 * time.Second, reported: 1}, {limit: time.Minute, reported: 1},
		{limit: time.Minute, edit: func(c *Config) { c.EnableJSONRPC = false }},
		{limit: time.Minute, edit: func(c *Config) { c.DeclaredOnly = true }},
		{limit: time.Minute, edit: func(c *Config) { c.HealthOnly = true }},
	} {
		core, logs := observer.New(zap.WarnLevel)
		cfg := DefaultConfig()
		cfg.JSONRPCMaxExecutionTime = c.limit
		if c.edit != nil {
			c.edit(cfg)
		}
		server, err := NewServer(cfg, zap.New(core), &mockStorage{})
		require.NoError(t, err, c.limit)
		t.Cleanup(func() { require.NoError(t, server.Stop(context.Background())) })
		assert.Len(t, logs.FilterMessage(msgJSONRPCTimeAboveWriteTimeout).All(), c.reported, "%+v", c)
	}
}

func TestNegativeJSONRPCTimeIsRefused(t *testing.T) {
	cfg := DefaultConfig()
	assert.Equal(t, 12*time.Second, cfg.JSONRPCMaxExecutionTime)
	cfg.JSONRPCMaxExecutionTime = -time.Second
	require.ErrorContains(t, cfg.Validate(), "execution time")
}

// REST reads through a GraphQL handler of its own when the server has a node
// proxy; that one has the time limit too. The limit of 1ns ends every query.
func TestRESTWithANodeProxyKeepsTheTimeLimit(t *testing.T) {
	client, err := rpc.Dial("http://127.0.0.1:1")
	require.NoError(t, err)
	t.Cleanup(client.Close)
	proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, nil, rpcproxy.DefaultConfig(), zap.NewNop())
	cfg := DefaultConfig()
	cfg.GraphQLMaxExecutionTime = time.Nanosecond
	server, err := NewServerWithOptions(cfg, zap.NewNop(), &asmStore{height: 7}, &ServerOptions{RPCProxy: proxy})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop(context.Background())) })

	w := httptest.NewRecorder()
	server.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/blocks", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
}
