package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
)

const testClientCap = 3

var createFilterMethods = []struct {
	method string
	params string
}{
	{"eth_newFilter", `[{}]`},
	{"eth_newBlockFilter", `[]`},
	{"eth_newPendingTransactionFilter", `[]`},
}

func clientCtx(addr string) context.Context {
	return middleware.WithClientAddr(context.Background(), addr)
}

func newCappedServer(t *testing.T, perClient int) *Server {
	t.Helper()
	s, _ := newLogLimitServer(0)
	t.Cleanup(s.Close)
	s.SetMaxFiltersPerClient(perClient)
	return s
}

func newFilterVia(s *Server, ctx context.Context, method, params string) (string, *Error) {
	res, err := s.HandleMethodDirect(ctx, method, json.RawMessage(params))
	if err != nil {
		return "", err
	}
	return res.(string), nil
}

func TestManagerCapsFiltersPerClient(t *testing.T) {
	fm := newTestFilterManager(t)
	fm.SetMaxFiltersPerClient(testClientCap)

	var first string
	for i := 0; i < testClientCap; i++ {
		id, err := fm.NewFilterForClient("192.0.2.1", BlockFilterType, nil, 0, false)
		require.NoError(t, err)
		if i == 0 {
			first = id
		}
	}
	_, err := fm.NewFilterForClient("192.0.2.1", BlockFilterType, nil, 0, false)
	require.ErrorIs(t, err, ErrTooManyClientFilters, "the client is at its cap")

	_, err = fm.NewFilterForClient("192.0.2.2", BlockFilterType, nil, 0, false)
	require.NoError(t, err, "another client is not affected")

	require.True(t, fm.RemoveFilter(first))
	_, err = fm.NewFilterForClient("192.0.2.1", BlockFilterType, nil, 0, false)
	require.NoError(t, err, "uninstalling returns the slot")
}

func TestManagerExpiryReturnsClientSlot(t *testing.T) {
	fm := newTestFilterManager(t)
	fm.SetMaxFiltersPerClient(1)

	id, err := fm.NewFilterForClient("192.0.2.1", BlockFilterType, nil, 0, false)
	require.NoError(t, err)
	_, err = fm.NewFilterForClient("192.0.2.1", BlockFilterType, nil, 0, false)
	require.ErrorIs(t, err, ErrTooManyClientFilters)

	// Age the filter past the manager's timeout instead of waiting for it.
	fm.mu.Lock()
	fm.filters[id].LastPollAt = time.Now().Add(-2 * fm.timeout)
	fm.mu.Unlock()
	fm.cleanup()
	_, err = fm.NewFilterForClient("192.0.2.1", BlockFilterType, nil, 0, false)
	require.NoError(t, err, "an expired filter returns the slot")
}

func TestManagerFallbackBucket(t *testing.T) {
	fm := newTestFilterManager(t)
	fm.SetMaxFiltersPerClient(2)
	// NewFilter has no client: those filters share one bucket.
	mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
	mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
	_, err := fm.NewFilter(BlockFilterType, nil, 0, false)
	require.ErrorIs(t, err, ErrTooManyClientFilters)
}

func TestCreateMethodsReturnLimitExceededPerClient(t *testing.T) {
	s := newCappedServer(t, 2)
	ctxA, ctxB := clientCtx("192.0.2.1"), clientCtx("192.0.2.2")

	_, err := newFilterVia(s, ctxA, "eth_newBlockFilter", `[]`)
	require.Nil(t, err)
	id, err := newFilterVia(s, ctxA, "eth_newFilter", `[{}]`)
	require.Nil(t, err)

	for _, m := range createFilterMethods {
		_, err := newFilterVia(s, ctxA, m.method, m.params)
		require.NotNil(t, err, m.method)
		assert.Equal(t, LimitExceeded, err.Code, m.method)
		assert.Contains(t, err.Message, "per client", m.method)
	}

	_, err = newFilterVia(s, ctxB, "eth_newFilter", `[{}]`)
	require.Nil(t, err, "another client may still create filters")

	res, err := s.HandleMethodDirect(ctxA, "eth_uninstallFilter", json.RawMessage(`["`+id+`"]`))
	require.Nil(t, err)
	assert.Equal(t, true, res)
	_, err = newFilterVia(s, ctxA, "eth_newPendingTransactionFilter", `[]`)
	require.Nil(t, err, "uninstalling returns the slot")
}

func TestNoClientAddressUsesOneBucket(t *testing.T) {
	s := newCappedServer(t, 2)
	for i := 0; i < 2; i++ {
		_, err := newFilterVia(s, context.Background(), "eth_newBlockFilter", `[]`)
		require.Nil(t, err)
	}
	_, err := newFilterVia(s, context.Background(), "eth_newBlockFilter", `[]`)
	require.NotNil(t, err)
	assert.Equal(t, LimitExceeded, err.Code)
}

// TestTrustedProxyClientsAreSeparate goes through the ClientIP middleware:
// two clients behind a trusted proxy are counted apart, and a client that
// writes X-Forwarded-For from an untrusted peer is counted as that peer.
func TestTrustedProxyClientsAreSeparate(t *testing.T) {
	s := newCappedServer(t, 1)
	trusted, err := middleware.ParseTrustedProxies([]string{"10.0.0.0/8"})
	require.NoError(t, err)
	h := middleware.ClientIP(trusted, zap.NewNop())(s)

	post := func(peer, xff string) (code int, rpcErr bool) {
		body := `{"jsonrpc":"2.0","id":1,"method":"eth_newBlockFilter","params":[]}`
		req := httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewBufferString(body))
		req.RemoteAddr = peer
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var resp struct {
			Error *Error `json:"error"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		return rec.Code, resp.Error != nil
	}

	_, failed := post("10.0.0.1:1000", "203.0.113.1")
	assert.False(t, failed, "first client behind the proxy")
	_, failed = post("10.0.0.1:1001", "203.0.113.1")
	assert.True(t, failed, "the same forwarded client is over its cap")
	_, failed = post("10.0.0.1:1002", "203.0.113.2")
	assert.False(t, failed, "a different forwarded client has its own cap")

	_, failed = post("192.0.2.9:1000", "198.51.100.1")
	assert.False(t, failed, "untrusted peer, first filter")
	_, failed = post("192.0.2.9:1001", "198.51.100.2")
	assert.True(t, failed, "a forged header from an untrusted peer does not make a new client")
}

func addressList(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`"0x%040x"`, i+1)
	}
	return "[" + strings.Join(items, ",") + "]"
}

func topicValues(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`"0x%064x"`, i+1)
	}
	return "[" + strings.Join(items, ",") + "]"
}

func TestLogFilterSizeCaps(t *testing.T) {
	cases := []struct {
		name   string
		filter string
		ok     bool
	}{
		{"four topic positions", `{"topics":[null,null,null,null]}`, true},
		{"five topic positions", `{"topics":[null,null,null,null,null]}`, false},
		{"1000 values in a position", `{"topics":[` + topicValues(maxLogFilterTopicValues) + `]}`, true},
		{"1001 values in a position", `{"topics":[` + topicValues(maxLogFilterTopicValues+1) + `]}`, false},
		{"1000 addresses", `{"address":` + addressList(maxLogFilterAddresses) + `}`, true},
		{"1001 addresses", `{"address":` + addressList(maxLogFilterAddresses+1) + `}`, false},
	}
	for _, method := range []string{"eth_newFilter", "eth_getLogs"} {
		for _, tc := range cases {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				s, _ := newLogLimitServer(0)
				defer s.Close()
				filter := strings.TrimSuffix(tc.filter, "}") + `,"fromBlock":"0x1","toBlock":"0x2"}`
				_, err := s.HandleMethodDirect(context.Background(), method, json.RawMessage(`[`+filter+`]`))
				if tc.ok {
					assert.Nil(t, err)
					return
				}
				require.NotNil(t, err)
				assert.Equal(t, InvalidParams, err.Code)
			})
		}
	}
}

// TestClientCapConcurrent creates and uninstalls filters from many clients at
// once: no client ever holds more than its cap and the counts return to zero.
func TestClientCapConcurrent(t *testing.T) {
	fm := newTestFilterManager(t)
	const clients, limit = 4, 3
	fm.SetMaxFiltersPerClient(limit)

	var wg sync.WaitGroup
	for c := 0; c < clients; c++ {
		wg.Add(1)
		go func(client string) {
			defer wg.Done()
			var ids []string
			for i := 0; i < 2*limit; i++ {
				id, err := fm.NewFilterForClient(client, BlockFilterType, nil, 0, false)
				if err == nil {
					ids = append(ids, id)
				}
			}
			if len(ids) != limit {
				t.Errorf("%s holds %d filters, want %d", client, len(ids), limit)
			}
			for _, id := range ids {
				fm.RemoveFilter(id)
			}
		}(fmt.Sprintf("192.0.2.%d", c+1))
	}
	wg.Wait()
	assert.Equal(t, 0, fm.FilterCount())
	_, err := fm.NewFilterForClient("192.0.2.1", BlockFilterType, nil, 0, false)
	assert.NoError(t, err)
}

// TestClientCapSameClientCreateRemoveExpire: 16 goroutines of one client
// create filters and remove them, some twice, while expiry sweeps run and
// age filters out. The client never holds more than its cap, and when all
// is done both the filter map and the per-client counts are empty.
func TestClientCapSameClientCreateRemoveExpire(t *testing.T) {
	fm := newTestFilterManager(t)
	const workers, rounds, limit = 16, 200, 4
	fm.SetMaxFiltersPerClient(limit)
	const client = "192.0.2.1"

	held := func() int {
		fm.mu.RLock()
		defer fm.mu.RUnlock()
		return fm.perClient[client]
	}

	stop := make(chan struct{})
	var sweeper sync.WaitGroup
	sweeper.Add(1)
	go func() {
		defer sweeper.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			// Age every filter past the timeout, then sweep.
			fm.mu.Lock()
			for _, f := range fm.filters {
				f.LastPollAt = time.Now().Add(-2 * fm.timeout)
			}
			fm.mu.Unlock()
			fm.cleanup()
		}
	}()

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				id, err := fm.NewFilterForClient(client, BlockFilterType, nil, 0, false)
				if err != nil {
					if !errors.Is(err, ErrTooManyClientFilters) {
						t.Errorf("unexpected error: %v", err)
					}
					continue
				}
				if n := held(); n > limit {
					t.Errorf("client holds %d filters, cap %d", n, limit)
				}
				fm.RemoveFilter(id)
				if w%2 == 0 {
					fm.RemoveFilter(id) // a second remove must not change the counts
				}
			}
		}(w)
	}
	wg.Wait()
	close(stop)
	sweeper.Wait()

	fm.mu.RLock()
	defer fm.mu.RUnlock()
	assert.Empty(t, fm.filters)
	assert.Empty(t, fm.perClient)
}
