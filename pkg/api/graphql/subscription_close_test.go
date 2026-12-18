package graphql

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/events"
)

const closedUpgradeWithin = 10 * time.Second

// TestSubscriptionUpgradeAfterCloseIsClosed: a connection whose upgrade
// passed the closed check of Handler and finished after Close is closed by
// the server, not served without an engine.
func TestSubscriptionUpgradeAfterCloseIsClosed(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)

	sub := NewSubscriptionServer(bus, zap.NewNop(), false)
	// The origin check runs inside the upgrade, after Handler's closed
	// check: closing here puts Close exactly between the two.
	sub.SetCheckOrigin(func(*http.Request) bool {
		sub.Close()
		return true
	})
	srv := httptest.NewServer(sub.Handler())
	t.Cleanup(srv.Close)

	dialer := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: closedUpgradeWithin}
	conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		return // refused outright: also correct
	}
	t.Cleanup(func() { _ = conn.Close() })

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(closedUpgradeWithin)))
	_, _, err = conn.ReadMessage()
	require.Error(t, err)
	if timeout, ok := err.(interface{ Timeout() bool }); ok {
		require.False(t, timeout.Timeout(), "the connection accepted around Close stayed open: %v", err)
	}
}
