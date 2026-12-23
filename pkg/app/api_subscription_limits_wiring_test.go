package app

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// TestAPISubscriptionLimitsAreWiredFromConfig: the api.graphql subscription
// limits of the configuration reach the API server of an App.
func TestAPISubscriptionLimitsAreWiredFromConfig(t *testing.T) {
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.GraphQL.MaxSubscriptionConnections = 1
		cfg.API.GraphQL.MaxSubscriptionsPerConnection = 1
	})
	url := "ws" + strings.TrimPrefix(base, "http") + "/graphql/ws"
	d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: 10 * time.Second}
	dial := func() *websocket.Conn {
		conn, _, err := d.Dial(url, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
		_ = conn.WriteJSON(map[string]any{"type": "connection_init"})
		return conn
	}
	type message struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Payload any    `json:"payload"`
	}

	first := dial()
	var m message
	require.NoError(t, first.ReadJSON(&m))
	require.Equal(t, "connection_ack", m.Type)

	_, res, err := d.Dial(url, nil)
	require.ErrorIs(t, err, websocket.ErrBadHandshake, "the second connection is refused")
	require.NoError(t, res.Body.Close())
	require.Equal(t, http.StatusTooManyRequests, res.StatusCode)

	for _, id := range []string{"a", "b"} {
		require.NoError(t, first.WriteJSON(map[string]any{"id": id, "type": "subscribe",
			"payload": map[string]any{"query": `subscription { newBlock { number } }`}}))
	}
	require.NoError(t, first.ReadJSON(&m))
	require.Equal(t, "error", m.Type)
	require.Equal(t, "b", m.ID)
}

// TestAPIClientConnectionLimitAndInitTimeoutAreWiredFromConfig: the per
// client connection limit and the init timeout of the configuration reach the
// API server of an App.
func TestAPIClientConnectionLimitAndInitTimeoutAreWiredFromConfig(t *testing.T) {
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.MaxSubscriptionConnectionsPerClient = 1
		cfg.API.SubscriptionInitTimeout = time.Second
	})
	url := "ws" + strings.TrimPrefix(base, "http") + "/graphql/ws"
	d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: 10 * time.Second}

	silent, _, err := d.Dial(url, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = silent.Close() })
	_, res, err := d.Dial(url, nil)
	require.ErrorIs(t, err, websocket.ErrBadHandshake, "the client's second connection is refused")
	require.NoError(t, res.Body.Close())
	require.Equal(t, http.StatusTooManyRequests, res.StatusCode)

	require.NoError(t, silent.SetReadDeadline(time.Now().Add(10*time.Second)))
	_, _, err = silent.ReadMessage()
	require.True(t, websocket.IsCloseError(err, 4408), "%v", err)
}
