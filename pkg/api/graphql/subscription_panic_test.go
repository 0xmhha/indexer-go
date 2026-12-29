package graphql

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/stream"
)

// The panicProbe subscription panics where its variables say.
func init() {
	RegisterSubscription("panicProbe", SubscriptionSpec{
		EventType: events.EventTypeBlock,
		Filter: func(variables map[string]interface{}) (*events.Filter, error) {
			if variables["in"] == "filter" {
				panic("secret filter value")
			}
			return nil, nil
		},
		Payload: func(events.Event) (interface{}, bool) { panic("secret payload value") },
	})
}

const probeQuery = `subscription { panicProbe }`

// panicFixture serves two connections at most: a bystander subscribed to new
// blocks, which must go on working, and the one that panics.
type panicFixture struct {
	bus       *events.EventBus
	server    *SubscriptionServer
	srv       *httptest.Server
	logs      *observer.ObservedLogs
	bystander *websocket.Conn
	blocks    uint64
}

const blockQuery = `subscription { newBlock { number } }`

func newPanicFixture(t *testing.T, direct bool, configure func(*SubscriptionServer)) *panicFixture {
	t.Helper()
	core, logs := observer.New(zap.ErrorLevel)
	bus, server, srv := newLimitServer(t, direct, zap.New(core))
	server.SetLimits(NewConnectionLimit(2), 0)
	if configure != nil {
		configure(server)
	}
	f := &panicFixture{bus: bus, server: server, srv: srv, logs: logs}
	f.bystander = requireAccepted(t, srv.URL)
	f.send(t, f.bystander, "o", blockQuery, nil)
	waitSubscribed(t, server, bus, 1)
	return f
}

// send writes a subscribe message.
func (f *panicFixture) send(t *testing.T, conn *websocket.Conn, id, query string, variables map[string]any) {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe",
		"payload": map[string]any{"query": query, "variables": variables}}))
}

// publish publishes a block and waits until the bystander receives it.
func (f *panicFixture) publish(t *testing.T) {
	t.Helper()
	f.blocks++
	require.True(t, f.bus.Publish(&events.BlockEvent{Number: f.blocks}))
	require.Equal(t, "next", readWS(t, f.bystander).Type)
}

// subscriptionContext returns the context of the subscription id.
func (f *panicFixture) subscriptionContext(t *testing.T, id string) context.Context {
	t.Helper()
	f.server.engineMu.Lock()
	defer f.server.engineMu.Unlock()
	for c := range f.server.clients {
		c.mu.Lock()
		sub := c.subscriptions[id]
		c.mu.Unlock()
		if sub != nil {
			return sub.ctx
		}
	}
	t.Fatalf("no subscription %q", id)
	return nil
}

// readWS reads one message.
func readWS(t *testing.T, conn *websocket.Conn) wsMsg {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(limitWithin)))
	var m wsMsg
	require.NoError(t, conn.ReadJSON(&m))
	return m
}

// requireEnded reads conn until it ends and checks how: closed with 1011 and
// no panic value, its slot returned, one error logged with a stack, and the
// bystander still served.
func (f *panicFixture) requireEnded(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(limitWithin)))
	var err error
	for err == nil {
		var data []byte
		_, data, err = conn.ReadMessage()
		assert.NotContains(t, string(data), "secret")
	}
	var closed *websocket.CloseError
	require.ErrorAs(t, err, &closed)
	assert.Equal(t, websocket.CloseInternalServerErr, closed.Code)
	assert.Equal(t, "internal error", closed.Text)

	eventuallyAccepted(t, f.srv.URL)
	f.publish(t)

	entries := f.logs.All()
	require.Len(t, entries, 1)
	assert.NotEmpty(t, entries[0].ContextMap()["stack"])
}

// TestReadPanicClosesTheConnection: a panic while handling a message closes
// that connection.
func TestReadPanicClosesTheConnection(t *testing.T) {
	f := newPanicFixture(t, false, nil)
	conn := requireAccepted(t, f.srv.URL)
	f.send(t, conn, "p", probeQuery, map[string]any{"in": "filter"})
	f.requireEnded(t, conn)
}

// TestReplayPanicClosesTheConnection: a panic while the history is replayed,
// which runs under the connection's and the engine's publishing locks, closes
// the connection and leaves no lock held.
func TestReplayPanicClosesTheConnection(t *testing.T) {
	f := newPanicFixture(t, false, nil)
	f.publish(t) // an event in the history
	conn := requireAccepted(t, f.srv.URL)
	f.send(t, conn, "p", probeQuery, map[string]any{"replayLast": 1})
	f.requireEnded(t, conn)

	f.send(t, f.bystander, "r", blockQuery, map[string]any{"replayLast": 1})
	require.Equal(t, "r", readWS(t, f.bystander).ID)
}

// TestWritePanicClosesTheConnection: a panic on the goroutine that writes,
// while its socket is corked, closes that connection.
func TestWritePanicClosesTheConnection(t *testing.T) {
	f := newPanicFixture(t, false, func(s *SubscriptionServer) {
		s.newBatchTimer = func(time.Duration) batchTimer { panic("secret timer value") }
	})
	conn := dialWS(t, f.srv.URL)
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init",
		"payload": map[string]any{"batchIntervalMs": 10}}))
	require.Equal(t, "connection_ack", readWS(t, conn).Type)
	f.send(t, conn, "b", blockQuery, nil)
	waitSubscribed(t, f.server, f.bus, 2)
	f.publish(t)
	f.requireEnded(t, conn)
}

// TestEventLoopPanicClosesTheConnection: in direct delivery, a panic while an
// event is encoded closes that connection.
func TestEventLoopPanicClosesTheConnection(t *testing.T) {
	f := newPanicFixture(t, true, nil)
	conn := requireAccepted(t, f.srv.URL)
	f.send(t, conn, "p", probeQuery, nil)
	waitSubscribed(t, f.server, f.bus, 2)
	f.publish(t)
	f.requireEnded(t, conn)
}

// TestResumePanicEndsTheSubscription: a panic while a resuming subscription
// encodes a stored event ends that subscription with a fixed error; the
// connection goes on.
func TestResumePanicEndsTheSubscription(t *testing.T) {
	f := newPanicFixture(t, false, func(s *SubscriptionServer) { s.SetOutbox(newHeldOutbox(1, 1<<30)) })
	f.send(t, f.bystander, "p", probeQuery, map[string]any{"fromSequence": "1"})
	m := readWS(t, f.bystander)
	require.Equal(t, "error", m.Type)
	require.Equal(t, "p", m.ID)
	require.JSONEq(t, `[{"message":"failed to create subscription"}]`, string(m.Payload))

	entries := f.logs.All()
	require.Len(t, entries, 1)
	assert.NotEmpty(t, entries[0].ContextMap()["stack"])
	f.publish(t)
}

// TestLivePanicEndsTheSubscription: a panic while a live event is encoded for
// a subscription ends that subscription with a fixed error; the connection
// goes on and the id can be used again.
func TestLivePanicEndsTheSubscription(t *testing.T) {
	f := newPanicFixture(t, false, nil)
	conn := requireAccepted(t, f.srv.URL)
	f.send(t, conn, "p", probeQuery, nil)
	waitSubscribed(t, f.server, f.bus, 2)
	ctx := f.subscriptionContext(t, "p")
	f.publish(t)
	m := readWS(t, conn)
	require.Error(t, ctx.Err(), "what belongs to the subscription ends with it")
	require.Equal(t, "error", m.Type)
	require.Equal(t, "p", m.ID)
	require.JSONEq(t, `[{"message":"internal error"}]`, string(m.Payload))

	entries := f.logs.All()
	require.Len(t, entries, 1)
	assert.NotEmpty(t, entries[0].ContextMap()["stack"])
	f.send(t, conn, "p", blockQuery, nil)
	waitSubscribed(t, f.server, f.bus, 2)
	f.publish(t)
	require.Equal(t, "next", readWS(t, conn).Type)
}

// TestEndedSubscriptionOfAReusedID: the end of a subscription the client
// completed is not told to the one that uses its id now.
func TestEndedSubscriptionOfAReusedID(t *testing.T) {
	ended := false
	now := &clientSubscription{id: "a", cancelFunc: func() { ended = true }}
	c := &subscriptionClient{logger: zap.NewNop(), subscriptions: map[string]*clientSubscription{"a": now}}
	require.Nil(t, c.endedMessage(stream.Frame{Sub: "a", Err: stream.ErrDelivery, Tag: &clientSubscription{id: "a"}}))
	require.Nil(t, c.endedMessage(stream.Frame{Sub: "b", Err: stream.ErrDelivery, Tag: &clientSubscription{id: "b"}}))
	require.False(t, ended)
	require.NotNil(t, c.endedMessage(stream.Frame{Sub: "a", Err: stream.ErrDelivery, Tag: now}))
	require.True(t, ended)
	require.Empty(t, c.subscriptions)
}
