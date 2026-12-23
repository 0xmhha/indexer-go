package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
)

// TestGraphQLNodeCallsHoldNoConnection: with every other pool connection
// taken, another query gets the API's reserved one while a query waits for the
// node.
func TestGraphQLNodeCallsHoldNoConnection(t *testing.T) {
	const address = `"0x0000000000000000000000000000000000000001"`
	// gate holds the node's answers of the query under test.
	var gate atomic.Pointer[chan struct{}]
	entered := make(chan struct{}, 16)
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		release := *gate.Load()
		entered <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":"0x10"}`, request.ID)
	}))
	t.Cleanup(node.Close)
	open := func() {}
	t.Cleanup(func() { open() }) // before the node closes

	s, cfg := executionFixture(t)
	require.NoError(t, s.InitExecution(t.Context(), cfg))
	client, err := rpc.DialContext(t.Context(), node.URL)
	require.NoError(t, err)
	t.Cleanup(client.Close)
	proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, s, nil, zap.NewNop())
	t.Cleanup(func() { _ = proxy.Stop() })
	handler, err := graphql.NewHandlerWithOptions(s, zap.NewNop(), &graphql.HandlerOptions{RPCProxy: proxy})
	require.NoError(t, err)

	lease, err := s.ReserveQueryReader(t.Context())
	require.NoError(t, err)
	defer lease.Close()
	for range 3 {
		conn, err := s.pool.Acquire(t.Context())
		require.NoError(t, err)
		defer conn.Release()
	}
	run := func(query string) string {
		ctx, cancel := context.WithTimeout(lease.Context(t.Context()), 10*time.Second)
		defer cancel()
		body, err := json.Marshal(handler.Execute(ctx, query, nil))
		require.NoError(t, err)
		return string(body)
	}

	for _, query := range []string{
		"{ latestHeight liveBalance(address: " + address + ") { balance } }",
		"{ addressOverview(address: " + address + ") { balance currentBalance nonce isContract } }",
		"{ liveBalance(address: \"0x0000000000000000000000000000000000000002\") { balance } }",
	} {
		waiting := make(chan string, 1)
		block := make(chan struct{})
		gate.Store(&block)
		open = sync.OnceFunc(func() { close(block) })
		go func() { waiting <- run(query) }()
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatal("the node was not asked: " + query)
		}
		assert.JSONEq(t, `{"data":{"latestHeight":"0"}}`, run("{ latestHeight }"), query)
		open()
		assert.NotContains(t, <-waiting, `"errors"`, query)
		for len(entered) > 0 {
			<-entered
		}
	}

	// The node is not held any more: the height is that of the database part,
	// and while the state is rewinding a query with a database part answers
	// the refusal. Node fields alone take no snapshot, and the ABI contractCall
	// reads from the store is not execution state.
	const contractCall = "{ contractCall(address: " + address + `, method: "name") { rawResult } }`
	assert.Contains(t, run("{ latestHeight liveBalance(address: "+address+") { balance } }"), `"extensions":{"snapshot":{"height":"0"}}`)
	notVerified := run(contractCall)
	assert.Contains(t, notVerified, "CONTRACT_NOT_VERIFIED")

	lease.Close()
	_, err = s.pool.Exec(t.Context(), "UPDATE exec_control SET rewinding=true WHERE id")
	require.NoError(t, err)
	body, err := json.Marshal(handler.Execute(t.Context(), "{ latestHeight liveBalance(address: "+address+") { balance } }", nil))
	require.NoError(t, err)
	assert.Contains(t, string(body), "rewind")
	body, err = json.Marshal(handler.Execute(t.Context(), contractCall, nil))
	require.NoError(t, err)
	assert.Equal(t, notVerified, string(body))
}
