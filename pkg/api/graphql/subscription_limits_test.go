package graphql

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/events"
)

const limitWithin = 5 * time.Second

// deliveries are the two ways subscriptions are served
// (api.subscription_engine).
var deliveries = []struct {
	name   string
	direct bool
}{{"engine", false}, {"direct", true}}

// newLimitServer serves subscriptions from a running bus.
func newLimitServer(t *testing.T, direct bool, logger *zap.Logger) (*events.EventBus, *SubscriptionServer, *httptest.Server) {
	t.Helper()
	bus := events.NewEventBus(1<<12, 1<<10)
	go bus.Run()
	t.Cleanup(bus.Stop)
	sub := NewSubscriptionServer(bus, logger, false)
	sub.SetDirect(direct)
	srv := httptest.NewServer(sub.Handler())
	t.Cleanup(srv.Close)
	t.Cleanup(sub.Close)
	return bus, sub, srv
}

func dialWS(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: limitWithin}
	conn, _, err := d.Dial("ws"+strings.TrimPrefix(url, "http"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(limitWithin)))
	return conn
}

// initWS sends connection_init and returns the server's first answer: nil
// when the connection is acknowledged, the read error otherwise.
func initWS(t *testing.T, conn *websocket.Conn) error {
	t.Helper()
	// A refused connection may be closed before the message is written.
	_ = conn.WriteJSON(map[string]any{"type": "connection_init"})
	var m wsMsg
	if err := conn.ReadJSON(&m); err != nil {
		return err
	}
	require.Equal(t, "connection_ack", m.Type)
	return nil
}

func requireAccepted(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	conn := dialWS(t, url)
	require.NoError(t, initWS(t, conn))
	return conn
}

func requireRefused(t *testing.T, url string) {
	t.Helper()
	d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: limitWithin}
	_, res, err := d.Dial("ws"+strings.TrimPrefix(url, "http"), nil)
	require.ErrorIs(t, err, websocket.ErrBadHandshake)
	defer func() { _ = res.Body.Close() }()
	require.Equal(t, http.StatusTooManyRequests, res.StatusCode)
	require.Equal(t, "application/json", res.Header.Get("Content-Type"))
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"code":"SUBSCRIPTION_REFUSED","error":"too many connections"}`, string(body))
}

// eventuallyAccepted waits for a connection slot to be returned.
func eventuallyAccepted(t *testing.T, url string) {
	t.Helper()
	require.Eventually(t, func() bool {
		d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: limitWithin}
		conn, _, err := d.Dial("ws"+strings.TrimPrefix(url, "http"), nil)
		if err != nil {
			return false
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(limitWithin))
		_ = conn.WriteJSON(map[string]any{"type": "connection_init"})
		var m wsMsg
		if conn.ReadJSON(&m) != nil || m.Type != "connection_ack" {
			_ = conn.Close()
			return false
		}
		return true
	}, limitWithin, 10*time.Millisecond, "the slot of an ended connection is returned")
}

// TestConnectionLimit: a connection over the limit is answered with 429, and
// every way a connection ends returns its slot.
func TestConnectionLimit(t *testing.T) {
	endings := []struct {
		name string
		end  func(t *testing.T, c *websocket.Conn)
	}{
		{"client closes", func(t *testing.T, c *websocket.Conn) {
			require.NoError(t, c.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(limitWithin)))
		}},
		{"client vanishes", func(t *testing.T, c *websocket.Conn) {
			require.NoError(t, c.UnderlyingConn().Close())
		}},
		{"client sends a message over the read limit", func(t *testing.T, c *websocket.Conn) {
			require.NoError(t, c.WriteMessage(websocket.TextMessage, make([]byte, maxMessageSize+1)))
		}},
	}
	for _, d := range deliveries {
		for _, e := range endings {
			t.Run(d.name+"/"+e.name, func(t *testing.T) {
				_, sub, srv := newLimitServer(t, d.direct, zap.NewNop())
				sub.SetLimits(NewConnectionLimit(2), 0)

				first := requireAccepted(t, srv.URL)
				requireAccepted(t, srv.URL)
				requireRefused(t, srv.URL)
				requireRefused(t, srv.URL) // a refusal takes no slot

				e.end(t, first)
				eventuallyAccepted(t, srv.URL)
				requireRefused(t, srv.URL)
			})
		}
	}
}

// TestFailedUpgradeTakesNoSlot: requests that never become a WebSocket
// connection do not count.
func TestFailedUpgradeTakesNoSlot(t *testing.T) {
	_, sub, srv := newLimitServer(t, false, zap.NewNop())
	sub.SetLimits(NewConnectionLimit(1), 0)
	for i := 0; i < 3; i++ {
		res, err := http.Get(srv.URL)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, http.StatusBadRequest, res.StatusCode, "the slot is returned: not 429")
	}
	requireAccepted(t, srv.URL)
	requireRefused(t, srv.URL)
}

// TestConnectionLimitIsShared: servers given one limit count together.
func TestConnectionLimitIsShared(t *testing.T) {
	limit := NewConnectionLimit(1)
	_, a, srvA := newLimitServer(t, false, zap.NewNop())
	_, b, srvB := newLimitServer(t, true, zap.NewNop())
	a.SetLimits(limit, 0)
	b.SetLimits(limit, 0)

	requireAccepted(t, srvA.URL)
	requireRefused(t, srvB.URL)
	a.Close()
	eventuallyAccepted(t, srvB.URL)
}

// TestNoLimitByDefault: without limits nothing is refused.
func TestNoLimitByDefault(t *testing.T) {
	require.Nil(t, NewConnectionLimit(0))
	_, sub, srv := newLimitServer(t, false, zap.NewNop())
	sub.SetLimits(NewConnectionLimit(0), 0)
	conn := requireAccepted(t, srv.URL)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		subscribeOn(t, conn, id)
	}
	require.Empty(t, sync_(t, conn))
}

// subscribeOn starts a newBlock subscription id on an open connection.
func subscribeOn(t *testing.T, conn *websocket.Conn, id string) {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe",
		"payload": map[string]any{"query": `subscription { newBlock { number } }`}}))
}

// sync_ returns the messages the server queued before it answered a ping:
// the server handles a connection's messages in order, so they are the
// answers to everything sent before.
func sync_(t *testing.T, conn *websocket.Conn) []wsMsg {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
	var out []wsMsg
	for {
		var m wsMsg
		require.NoError(t, conn.ReadJSON(&m))
		if m.Type == "pong" {
			return out
		}
		out = append(out, m)
	}
}

// publishAndReceive publishes a block and returns the ids that got it.
func publishAndReceive(t *testing.T, bus *events.EventBus, conn *websocket.Conn, seq uint64, want int) []string {
	t.Helper()
	ev := &events.BlockEvent{Number: seq}
	ev.SetSequence(seq)
	require.True(t, bus.Publish(ev))
	var ids []string
	for len(ids) < want {
		var m wsMsg
		require.NoError(t, conn.ReadJSON(&m))
		require.Equal(t, "next", m.Type, "%s", m.Payload)
		ids = append(ids, m.ID)
	}
	return ids
}

func requireLimitError(t *testing.T, msgs []wsMsg, id string) {
	t.Helper()
	require.Len(t, msgs, 1)
	require.Equal(t, "error", msgs[0].Type)
	require.Equal(t, id, msgs[0].ID)
	require.JSONEq(t, `[{"message":"too many subscriptions on this connection (limit 2)",
		"extensions":{"code":"TOO_MANY_SUBSCRIPTIONS","limit":2}}]`, string(msgs[0].Payload))
}

// TestSubscriptionsPerConnectionLimit: a subscription over the limit gets an
// error for its id; the connection and its subscriptions go on, and only
// running subscriptions count.
func TestSubscriptionsPerConnectionLimit(t *testing.T) {
	for _, d := range deliveries {
		t.Run(d.name, func(t *testing.T) {
			bus, sub, srv := newLimitServer(t, d.direct, zap.NewNop())
			sub.SetLimits(nil, 2)
			conn := requireAccepted(t, srv.URL)

			// Refused requests take no place.
			require.NoError(t, conn.WriteJSON(map[string]any{"id": "bad", "type": "subscribe",
				"payload": map[string]any{"query": `subscription { nothing }`}}))
			require.Len(t, sync_(t, conn), 1)

			subscribeOn(t, conn, "a")
			subscribeOn(t, conn, "b")
			require.Empty(t, sync_(t, conn))
			subscribeOn(t, conn, "c")
			requireLimitError(t, sync_(t, conn), "c")
			require.ElementsMatch(t, []string{"a", "b"}, publishAndReceive(t, bus, conn, 1, 2))

			// A repeated id is not another subscription: it is answered as
			// without a limit (the engine refuses it, direct delivery
			// replaces the subscription).
			subscribeOn(t, conn, "b")
			for _, m := range sync_(t, conn) {
				require.NotContains(t, string(m.Payload), "TOO_MANY_SUBSCRIPTIONS")
			}
			require.ElementsMatch(t, []string{"a", "b"}, publishAndReceive(t, bus, conn, 2, 2))

			// complete frees a place, once.
			for i := 0; i < 2; i++ {
				require.NoError(t, conn.WriteJSON(map[string]any{"id": "a", "type": "complete"}))
			}
			require.NoError(t, conn.WriteJSON(map[string]any{"id": "unknown", "type": "complete"}))
			subscribeOn(t, conn, "c")
			require.Empty(t, sync_(t, conn))
			subscribeOn(t, conn, "d")
			requireLimitError(t, sync_(t, conn), "d")
			require.ElementsMatch(t, []string{"b", "c"}, publishAndReceive(t, bus, conn, 3, 2))
		})
	}
}

// eventLoops counts the goroutines serving direct subscriptions.
func eventLoops() int {
	buf := make([]byte, 1<<20)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), ".(*subscriptionClient).eventLoop(")
}

// TestRepeatedIDKeepsOneEventLoop: subscribing an id again, as direct
// delivery allows, leaves one goroutine for it.
func TestRepeatedIDKeepsOneEventLoop(t *testing.T) {
	_, sub, srv := newLimitServer(t, true, zap.NewNop())
	sub.SetLimits(nil, 1)
	conn := requireAccepted(t, srv.URL)
	for i := 0; i < 20; i++ {
		subscribeOn(t, conn, "a")
	}
	require.Empty(t, sync_(t, conn))
	require.Eventually(t, func() bool { return eventLoops() == 1 }, limitWithin, 10*time.Millisecond,
		"%d event loops for one subscription id", eventLoops())
}

// TestRepeatedIDKeepsQueuedEvents: the events queued for a direct
// subscription are still sent when its id is subscribed again.
func TestRepeatedIDKeepsQueuedEvents(t *testing.T) {
	bus, _, srv := newLimitServer(t, true, zap.NewNop())
	conn := requireAccepted(t, srv.URL)
	subscribeOn(t, conn, "a")
	require.Empty(t, sync_(t, conn))

	const rounds, blocks = 20, 100
	var seq uint64
	for round := 0; round < rounds; round++ {
		for i := 0; i < blocks; i++ {
			seq++
			ev := &events.BlockEvent{Number: seq}
			ev.SetSequence(seq)
			require.True(t, bus.Publish(ev))
		}
		subscribeOn(t, conn, "a")
		// Each round is read before the next, so no buffer overflows.
		for i := 0; i < blocks; i++ {
			var m wsMsg
			require.NoError(t, conn.ReadJSON(&m), "round %d, event %d", round, i)
			require.Equal(t, "next", m.Type)
		}
	}
}

// TestCloseTwiceWithDirectConnections: a second Close, with connections of
// direct delivery still ending, does nothing.
func TestCloseTwiceWithDirectConnections(t *testing.T) {
	_, sub, srv := newLimitServer(t, true, zap.NewNop())
	requireAccepted(t, srv.URL)
	client := &subscriptionClient{shutdown: make(chan struct{})} // never ends
	require.True(t, sub.register(client))
	sub.Close()
	require.NotPanics(t, sub.Close)
	require.False(t, sub.register(&subscriptionClient{}))
}

// TestEndedConnectionsAreForgotten: the server keeps no record of a
// connection that ended.
func TestEndedConnectionsAreForgotten(t *testing.T) {
	for _, d := range deliveries {
		t.Run(d.name, func(t *testing.T) {
			_, sub, srv := newLimitServer(t, d.direct, zap.NewNop())
			open := func() int {
				sub.engineMu.Lock()
				defer sub.engineMu.Unlock()
				return len(sub.clients)
			}
			conn := requireAccepted(t, srv.URL)
			require.Equal(t, 1, open())
			require.NoError(t, conn.Close())
			require.Eventually(t, func() bool { return open() == 0 }, limitWithin, time.Millisecond)
		})
	}
}

// requireNoNewGoroutines waits for the goroutines started after ignore was
// taken to end.
func requireNoNewGoroutines(t *testing.T, ignore goleak.Option) {
	t.Helper()
	deadline := time.Now().Add(limitWithin)
	for {
		err := goleak.Find(ignore) // retries with back-off itself
		if err == nil {
			return
		}
		require.True(t, time.Now().Before(deadline), "goroutines outlived Close: %v", err)
	}
}

// TestSubscriptionServerCloseEndsConnections: Close closes the connections
// of either delivery, and their goroutines end.
func TestSubscriptionServerCloseEndsConnections(t *testing.T) {
	for _, d := range deliveries {
		t.Run(d.name, func(t *testing.T) {
			bus, sub, srv := newLimitServer(t, d.direct, zap.NewNop())
			// The server's own goroutines (the engine's) end with Close
			// too, so only the bus and the listener are running here.
			sub.stopEngine()
			before := goleak.IgnoreCurrent()

			subscribed := requireAccepted(t, srv.URL)
			subscribeOn(t, subscribed, "a")
			subscribeOn(t, subscribed, "b")
			require.Empty(t, sync_(t, subscribed))
			idle := requireAccepted(t, srv.URL)

			sub.Close()
			for _, c := range []*websocket.Conn{subscribed, idle} {
				_, _, err := c.ReadMessage()
				var closed *websocket.CloseError
				require.True(t, errors.As(err, &closed), "closed by the server: %v", err)
				require.Equal(t, websocket.CloseGoingAway, closed.Code)
				_ = c.Close()
			}
			requireNoNewGoroutines(t, before)
			require.Eventually(t, func() bool { return bus.SubscriberCount() == 0 }, limitWithin, 10*time.Millisecond)
		})
	}
}

// TestCloseEndsAStalledDirectConnection: a direct connection whose client
// stopped reading, with a write blocked, ends within the bound of a
// disconnect, not of an ordinary write.
func TestCloseEndsAStalledDirectConnection(t *testing.T) {
	core, logs := observer.New(zapcore.WarnLevel)
	bus, sub, srv := newLimitServer(t, true, zap.New(core))
	before := goleak.IgnoreCurrent()
	conn := requireAccepted(t, srv.URL)
	require.NoError(t, conn.WriteJSON(map[string]any{"id": "l", "type": "subscribe",
		"payload": map[string]any{"query": logsQuery}}))
	require.Empty(t, sync_(t, conn))

	// The client reads no more; a full send buffer shows the writer is
	// stuck.
	var seq uint64
	require.Eventually(t, func() bool {
		for i := 0; i < 64; i++ {
			seq++
			bus.Publish(sequencedLog(seq, 32<<10))
		}
		return logs.FilterMessage("send buffer full, dropping message").Len() > 0
	}, limitWithin, time.Millisecond)

	start := time.Now()
	sub.Close()
	requireNoNewGoroutines(t, before)
	require.Less(t, time.Since(start), writeWait/2)
}
