package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// twoChains are two running chains, "a" and "b", over one store and bus.
type twoChains struct{ oneChain }

func (c twoChains) ChainStore(id string) (port.QueryStore, *events.EventBus, bool) {
	if id != "a" && id != "b" {
		return nil, nil, false
	}
	return c.store, c.bus, true
}

func (c twoChains) ListChains() []*multichain.ChainInfo {
	return []*multichain.ChainInfo{{ID: "a"}, {ID: "b"}}
}

// initSubscription sends connection_init and returns nil once the server
// acknowledges, the read error otherwise.
func initSubscription(t *testing.T, conn *websocket.Conn) error {
	t.Helper()
	_ = conn.WriteJSON(map[string]any{"type": "connection_init"})
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(subscriptionStopWithin)))
	var m map[string]any
	return conn.ReadJSON(&m)
}

// requireTooMany requires an upgrade of path to be answered with 429.
func requireTooMany(t *testing.T, srv *httptest.Server, path string) {
	t.Helper()
	dialer := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: subscriptionStopWithin}
	_, res, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, nil)
	require.ErrorIs(t, err, websocket.ErrBadHandshake)
	require.NoError(t, res.Body.Close())
	require.Equal(t, http.StatusTooManyRequests, res.StatusCode)
}

// TestSubscriptionConnectionLimitIsForTheServer: api.graphql.
// max_subscription_connections counts the connections of every endpoint of
// the server: in multichain mode those of all chains together.
func TestSubscriptionConnectionLimitIsForTheServer(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)

	tests := []struct {
		name          string
		multichain    bool
		direct        bool
		first, second string
	}{
		{"single chain", false, false, "/graphql/ws", "/graphql/ws"},
		{"single chain direct", false, true, "/graphql/ws", "/graphql/ws"},
		{"multichain", true, false, "/chains/a/graphql/ws", "/chains/b/graphql/ws"},
		{"multichain direct", true, true, "/chains/a/graphql/ws", "/chains/b/graphql/ws"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.DirectSubscriptions = tt.direct
			cfg.GraphQLMaxSubscriptionConnections = 1
			var opts *ServerOptions
			var store port.QueryStore = &mockStorage{}
			if tt.multichain {
				opts = &ServerOptions{Chains: twoChains{oneChain{store: store, bus: bus}}}
				store = nil
			}
			s, err := NewServerWithOptions(cfg, zap.NewNop(), store, opts)
			require.NoError(t, err)
			s.SetEventBus(bus)
			srv := httptest.NewServer(s.Router())
			t.Cleanup(srv.Close)

			held := dialSubscription(t, srv, tt.first)
			require.NoError(t, initSubscription(t, held))
			requireTooMany(t, srv, tt.second)

			require.NoError(t, s.Stop(context.Background()))
			requireClosedByServer(t, held)
		})
	}
}

// TestSubscriptionsPerConnectionLimitInBothModes: api.graphql.
// max_subscriptions_per_connection reaches the root's and every chain's
// subscription server.
func TestSubscriptionsPerConnectionLimitInBothModes(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)
	for name, tt := range map[string]struct {
		path string
		opts *ServerOptions
	}{
		"single chain": {"/graphql/ws", nil},
		"multichain":   {"/chains/b/graphql/ws", &ServerOptions{Chains: twoChains{oneChain{store: &mockStorage{}, bus: bus}}}},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.GraphQLMaxSubscriptionsPerConnection = 1
			var store port.QueryStore
			if tt.opts == nil {
				store = &mockStorage{}
			}
			s, err := NewServerWithOptions(cfg, zap.NewNop(), store, tt.opts)
			require.NoError(t, err)
			t.Cleanup(func() { _ = s.Stop(context.Background()) })
			s.SetEventBus(bus)
			srv := httptest.NewServer(s.Router())
			t.Cleanup(srv.Close)

			conn := dialSubscription(t, srv, tt.path)
			require.NoError(t, initSubscription(t, conn))
			for _, id := range []string{"a", "b"} {
				require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe",
					"payload": map[string]any{"query": `subscription { newBlock { number } }`}}))
			}
			var m struct {
				ID, Type string
				Payload  json.RawMessage
			}
			require.NoError(t, conn.ReadJSON(&m))
			require.Equal(t, "b", m.ID)
			require.Equal(t, "error", m.Type)
			require.Contains(t, string(m.Payload), "TOO_MANY_SUBSCRIPTIONS")
		})
	}
}

// TestSubscriptionLimitsValidation: negative limits are refused.
func TestSubscriptionLimitsValidation(t *testing.T) {
	for name, set := range map[string]func(*Config){
		"connections":                  func(c *Config) { c.GraphQLMaxSubscriptionConnections = -1 },
		"subscriptions per connection": func(c *Config) { c.GraphQLMaxSubscriptionsPerConnection = -1 },
	} {
		cfg := DefaultConfig()
		set(cfg)
		require.Error(t, cfg.Validate(), name)
	}
}
