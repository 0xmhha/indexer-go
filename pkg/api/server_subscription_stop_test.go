package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/events"
)

const (
	engineSubscriberPrefix = "graphql-engine/"
	subscriptionStopWithin = 10 * time.Second
)

// engineSubscribers counts the subscription engines' bus subscriptions.
func engineSubscribers(bus *events.EventBus) int {
	n := 0
	for _, info := range bus.GetAllSubscriberInfo() {
		if strings.HasPrefix(string(info.ID), engineSubscriberPrefix) {
			n++
		}
	}
	return n
}

// requireClosedByServer reads from conn until it fails, which it must do
// when the server closes the connection.
func requireClosedByServer(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(subscriptionStopWithin)))
	_, _, err := conn.ReadMessage()
	require.Error(t, err)
	if timeout, ok := err.(interface{ Timeout() bool }); ok {
		require.False(t, timeout.Timeout(), "the connection stayed open: %v", err)
	}
}

func dialSubscription(t *testing.T, srv *httptest.Server, path string) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: subscriptionStopWithin}
	conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// TestServerStopClosesSubscriptionEngine: stopping the server ends the
// subscription engine, which closes the client connections and leaves no
// subscription on the event bus.
func TestServerStopClosesSubscriptionEngine(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)

	cfg := DefaultConfig()
	s, err := NewServer(cfg, zap.NewNop(), &mockStorage{})
	require.NoError(t, err)
	s.SetEventBus(bus)
	require.Equal(t, 1, engineSubscribers(bus), "the engine subscribes once the server has a bus")

	srv := httptest.NewServer(s.Router())
	t.Cleanup(srv.Close)
	conn := dialSubscription(t, srv, "/graphql/ws")

	require.NoError(t, s.Stop(context.Background()))

	require.Equal(t, 0, engineSubscribers(bus), "the engine's bus subscription outlived the server")
	requireClosedByServer(t, conn)
}

// TestChainRoutesStopClosesSubscriptionEngine: the same for the routes of a
// chain in multichain mode.
func TestChainRoutesStopClosesSubscriptionEngine(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)

	cfg := DefaultConfig()
	s, err := NewServerWithOptions(cfg, zap.NewNop(), nil, &ServerOptions{Chains: oneChain{store: &mockStorage{}, bus: bus}})
	require.NoError(t, err)

	srv := httptest.NewServer(s.Router())
	t.Cleanup(srv.Close)
	conn := dialSubscription(t, srv, "/chains/a/graphql/ws")
	require.Equal(t, 1, engineSubscribers(bus), "the chain's handlers started an engine")

	require.NoError(t, s.Stop(context.Background()))

	require.Equal(t, 0, engineSubscribers(bus), "the chain's engine subscription outlived the server")
	requireClosedByServer(t, conn)
}

// TestSubscriptionServerCloseIsIdempotent: Close can be called again, and
// afterwards the server starts no engine and serves no connection.
func TestSubscriptionServerCloseIsIdempotent(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)

	sub := graphql.NewSubscriptionServer(bus, zap.NewNop(), false)
	require.Equal(t, 1, engineSubscribers(bus))

	sub.Close()
	sub.Close()
	require.Equal(t, 0, engineSubscribers(bus))

	// A bus assigned after Close does not bring the engine back.
	sub.SetEventBus(bus)
	require.Equal(t, 0, engineSubscribers(bus))

	rec := httptest.NewRecorder()
	sub.Handler()(rec, httptest.NewRequest(http.MethodGet, "/graphql/ws", nil))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}
