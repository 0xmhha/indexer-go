package graphql

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

const newBlockQuery = `subscription { newBlock { number } }`

// heldOutbox holds n block events; its reads above holdAfter wait for release
// or their context.
type heldOutbox struct {
	n         uint64
	holdAfter uint64
	release   chan struct{}

	mu        sync.Mutex
	pruned    uint64
	held      int
	cancelled int
}

func newHeldOutbox(n, holdAfter uint64) *heldOutbox {
	return &heldOutbox{n: n, holdAfter: holdAfter, release: make(chan struct{})}
}

func (o *heldOutbox) ReadOutbox(ctx context.Context, after uint64, limit int) ([]port.OutboxEntry, error) {
	o.mu.Lock()
	hold := after >= o.holdAfter
	if hold {
		o.held++
	}
	o.mu.Unlock()
	if hold {
		select {
		case <-o.release:
		case <-ctx.Done():
			o.mu.Lock()
			o.cancelled++
			o.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []port.OutboxEntry
	for seq := max(after, o.pruned) + 1; seq <= o.n && len(out) < limit; seq++ {
		data, err := events.MarshalEvent(&events.BlockEvent{Number: seq})
		if err != nil {
			return nil, err
		}
		out = append(out, port.OutboxEntry{Seq: seq, Type: string(events.EventTypeBlock), Data: data})
	}
	return out, nil
}

func (o *heldOutbox) LastOutboxSeq(context.Context) (uint64, error) { return o.n, nil }

func (o *heldOutbox) counts() (held, cancelled int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.held, o.cancelled
}

func send(t *testing.T, conn *websocket.Conn, id, kind string, from int) {
	t.Helper()
	msg := map[string]any{"id": id, "type": kind}
	if kind == "subscribe" {
		payload := map[string]any{"query": newBlockQuery}
		if from > 0 {
			payload["variables"] = map[string]any{"fromSequence": from}
		}
		msg["payload"] = payload
	}
	require.NoError(t, conn.WriteJSON(msg))
}

func read(t *testing.T, conn *websocket.Conn) wsMsg {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(limitWithin)))
	var m wsMsg
	require.NoError(t, conn.ReadJSON(&m))
	return m
}

func newCatchUpServer(t *testing.T, ob *heldOutbox, configure func(*SubscriptionServer)) (*events.EventBus, *SubscriptionServer, string) {
	t.Helper()
	bus := events.NewEventBus(1<<12, 1<<10)
	go bus.Run()
	t.Cleanup(bus.Stop)
	sub := NewSubscriptionServer(nil, zap.NewNop(), true)
	if configure != nil {
		configure(sub)
	}
	sub.SetOutbox(ob)
	sub.SetEventBus(bus)
	srv := httptest.NewServer(sub)
	t.Cleanup(srv.Close)
	t.Cleanup(sub.Close)
	return bus, sub, srv.URL
}

// TestRetryLaterKeepsTheConnection: a resume that waits too long for a read
// gets RETRY_LATER for its id, when it subscribes or later; the connection
// and its other subscriptions go on and the id and its place in the limit are
// free again.
func TestRetryLaterKeepsTheConnection(t *testing.T) {
	ob := newHeldOutbox(600, 256)
	bus, _, url := newCatchUpServer(t, ob, func(s *SubscriptionServer) {
		s.readWait = 100 * time.Millisecond
		s.SetCatchUpReads(1)
		s.SetLimits(nil, 2)
	})
	conn := requireAccepted(t, url)
	send(t, conn, "live", "subscribe", 0)
	send(t, conn, "a", "subscribe", 1)

	for want := uint64(1); want <= 256; want++ {
		m := read(t, conn)
		require.Equal(t, "a", m.ID)
		require.Equal(t, want, nextSequence(t, m))
	}
	m := read(t, conn)
	require.Equal(t, "error", m.Type)
	require.Equal(t, "a", m.ID)
	require.Contains(t, string(m.Payload), `"code":"RETRY_LATER"`)
	require.Contains(t, string(m.Payload), `"retryAfterMs":5000`)

	// The read of the first one was cancelled with it, so this one waits for
	// its own, synchronously.
	send(t, conn, "a", "subscribe", 300)
	m = read(t, conn)
	require.Equal(t, "error", m.Type)
	require.Contains(t, string(m.Payload), `"code":"RETRY_LATER"`)

	require.True(t, bus.Publish(&events.BlockEvent{Number: 601}))
	m = read(t, conn)
	require.Equal(t, "next", m.Type)
	require.Equal(t, "live", m.ID)

	close(ob.release)
	send(t, conn, "a", "subscribe", 599)
	for want := uint64(599); want <= 600; want++ {
		require.Equal(t, want, nextSequence(t, read(t, conn)))
	}
}

// TestPrunedWhileCatchingUp: SEQUENCE_TOO_OLD found during the catch-up ends
// that subscription alone, with the oldest sequence kept.
func TestPrunedWhileCatchingUp(t *testing.T) {
	ob := newHeldOutbox(600, 256)
	_, _, url := newCatchUpServer(t, ob, nil)
	conn := requireAccepted(t, url)
	send(t, conn, "a", "subscribe", 1)
	for range 256 {
		read(t, conn)
	}
	ob.mu.Lock()
	ob.pruned = 400
	ob.mu.Unlock()
	close(ob.release)
	code, ext := readErrorCode(t, conn)
	require.Equal(t, "SEQUENCE_TOO_OLD", code)
	require.EqualValues(t, 401, ext["oldest"])
	send(t, conn, "a", "subscribe", 599)
	require.Equal(t, uint64(599), nextSequence(t, read(t, conn)))
}

// TestCompleteDuringCatchUp: complete ends the catch-up's read at once and
// frees the subscription's place in the limit, which it held meanwhile.
func TestCompleteDuringCatchUp(t *testing.T) {
	ob := newHeldOutbox(600, 256)
	_, _, url := newCatchUpServer(t, ob, func(s *SubscriptionServer) { s.SetLimits(nil, 1) })
	conn := requireAccepted(t, url)
	send(t, conn, "a", "subscribe", 1)
	for range 256 {
		read(t, conn)
	}
	require.Eventually(t, func() bool { held, _ := ob.counts(); return held == 1 }, limitWithin, time.Millisecond)

	send(t, conn, "b", "subscribe", 0)
	code, _ := readErrorCode(t, conn)
	require.Equal(t, "TOO_MANY_SUBSCRIPTIONS", code, "a subscription catching up counts")

	send(t, conn, "a", "complete", 0)
	require.Eventually(t, func() bool { _, cancelled := ob.counts(); return cancelled == 1 }, limitWithin, time.Millisecond)
	send(t, conn, "b", "subscribe", 0)
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
	require.Equal(t, "pong", read(t, conn).Type, "no error for b")
}

// TestCatchUpEndsWithTheConnection: closing the connection or the server ends
// the read.
func TestCatchUpEndsWithTheConnection(t *testing.T) {
	for name, end := range map[string]func(*SubscriptionServer, *websocket.Conn){
		"client": func(_ *SubscriptionServer, c *websocket.Conn) { _ = c.Close() },
		"server": func(s *SubscriptionServer, _ *websocket.Conn) { s.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			ob := newHeldOutbox(600, 256)
			_, sub, url := newCatchUpServer(t, ob, nil)
			conn := requireAccepted(t, url)
			send(t, conn, "a", "subscribe", 1)
			require.Eventually(t, func() bool { held, _ := ob.counts(); return held == 1 }, limitWithin, time.Millisecond)
			end(sub, conn)
			require.Eventually(t, func() bool { _, cancelled := ob.counts(); return cancelled == 1 }, limitWithin, time.Millisecond)
		})
	}
}

// TestConnectionLimitPerClient: one client address over its limit is answered
// with 429 while another is served; a closed connection and a failed upgrade
// return their place.
func TestConnectionLimitPerClient(t *testing.T) {
	_, sub, _ := newLimitServer(t, false, zap.NewNop())
	sub.SetLimits(NewClientConnectionLimit(0, 1), 0)
	serveAs := func(addr string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if addr != "" {
				r = r.WithContext(apimiddleware.WithClientAddr(r.Context(), addr))
			}
			sub.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	one, two, peer := serveAs("192.0.2.1"), serveAs("192.0.2.2"), serveAs("")

	res, err := http.Get(one) // not a WebSocket upgrade
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	require.Equal(t, http.StatusBadRequest, res.StatusCode)

	first := requireAccepted(t, one)
	requireRefused(t, one)
	requireAccepted(t, two)
	requireAccepted(t, peer)
	requireRefused(t, peer)
	require.NoError(t, first.Close())
	eventuallyAccepted(t, one)
}

// TestConnectionLimitTotalAndPerClient: a refusal by one bound takes no place
// of the other.
func TestConnectionLimitTotalAndPerClient(t *testing.T) {
	l := NewClientConnectionLimit(2, 1)
	require.True(t, l.acquire("a"))
	require.False(t, l.acquire("a"))
	require.True(t, l.acquire("b"))
	require.False(t, l.acquire("c"))
	l.release("a")
	require.True(t, l.acquire("c"))
	l.release("b")
	l.release("c")
	require.Empty(t, l.clients)
	require.Zero(t, l.open)
	require.Nil(t, NewClientConnectionLimit(0, 0))
}

// TestInitTimeout: a connection without connection_init in time is closed
// with 4408; one that sends it stays.
func TestInitTimeout(t *testing.T) {
	_, sub, srv := newLimitServer(t, false, zap.NewNop())
	sub.SetInitTimeout(200 * time.Millisecond)
	sub.SetLimits(NewConnectionLimit(2), 0)

	silent := dialWS(t, srv.URL)
	initialised := requireAccepted(t, srv.URL)
	_, _, err := silent.ReadMessage()
	require.True(t, websocket.IsCloseError(err, closeInitTimeout), "%v", err)
	require.True(t, strings.Contains(err.Error(), "Connection initialisation timeout"))

	require.NoError(t, initialised.WriteJSON(map[string]any{"type": "ping"}))
	require.Equal(t, "pong", read(t, initialised).Type)
	eventuallyAccepted(t, srv.URL)
}
