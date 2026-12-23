package graphql

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/0xmhha/indexer-go/pkg/events"
)

// dialBatch connects and sends connection_init with payload, returning the
// server's answer as read.
func dialBatch(t *testing.T, url string, payload any) (*websocket.Conn, []byte) {
	t.Helper()
	conn := dialWS(t, url)
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init", "payload": payload}))
	return conn, readRaw(t, conn)
}

// readRaw reads one text frame.
func readRaw(t *testing.T, conn *websocket.Conn) []byte {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(limitWithin)))
	kind, data, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, websocket.TextMessage, kind)
	return data
}

// readBatch reads one frame that must be an array of "next" messages.
func readBatch(t *testing.T, conn *websocket.Conn) []wsMsg {
	t.Helper()
	data := readRaw(t, conn)
	require.True(t, bytes.HasPrefix(data, []byte("[")), "an array, not %s", data)
	var msgs []wsMsg
	require.NoError(t, json.Unmarshal(data, &msgs))
	require.NotEmpty(t, msgs)
	for _, m := range msgs {
		require.Equal(t, "next", m.Type)
	}
	return msgs
}

func subscribeOnBatch(t *testing.T, conn *websocket.Conn, id, query string, variables map[string]any) {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe",
		"payload": map[string]any{"query": query, "variables": variables}}))
}

// manualTimer is a batch interval the test ends.
type manualTimer struct {
	d       time.Duration
	fire    chan time.Time
	stopped atomic.Bool
}

// manualTimers hands the server's batch timers to the test.
type manualTimers chan *manualTimer

func (m manualTimers) start(d time.Duration) batchTimer {
	t := &manualTimer{d: d, fire: make(chan time.Time, 1)}
	m <- t
	return batchTimer{expired: t.fire, stop: func() bool { return t.stopped.CompareAndSwap(false, true) }}
}

// running returns the next timer that was not stopped: its frames are held.
func (m manualTimers) running(t *testing.T) *manualTimer {
	t.Helper()
	deadline := time.After(limitWithin)
	for {
		select {
		case timer := <-m:
			if !timer.stopped.Load() {
				return timer
			}
		case <-deadline:
			require.FailNow(t, "no batch is held")
		}
	}
}

// newBatchServer serves engine subscriptions whose batch intervals end when
// the test says.
func newBatchServer(t *testing.T, buffer int) (*events.EventBus, *SubscriptionServer, *httptest.Server, manualTimers) {
	t.Helper()
	bus, sub, srv := newEngineServer(t, buffer)
	timers := make(manualTimers, 4096)
	sub.newBatchTimer = timers.start
	t.Cleanup(sub.Close)
	return bus, sub, srv, timers
}

// batching connects with the given batch size and an interval of 100 ms.
func batching(t *testing.T, url string, size int) *websocket.Conn {
	t.Helper()
	conn, ack := dialBatch(t, url, map[string]any{"batchIntervalMs": 100, "maxBatchSize": size})
	require.JSONEq(t, fmt.Sprintf(`{"type":"connection_ack","payload":{"batchIntervalMs":100,"maxBatchSize":%d}}`, size), string(ack))
	return conn
}

func sequences(t *testing.T, msgs []wsMsg) []uint64 {
	t.Helper()
	var out []uint64
	for _, m := range msgs {
		out = append(out, nextSequence(t, m))
	}
	return out
}

func readObject(t *testing.T, conn *websocket.Conn) wsMsg {
	t.Helper()
	data := readRaw(t, conn)
	require.True(t, bytes.HasPrefix(data, []byte("{")), "an object, not %s", data)
	var m wsMsg
	require.NoError(t, json.Unmarshal(data, &m))
	return m
}

func publishLogs(t *testing.T, bus *events.EventBus, from, to uint64) {
	t.Helper()
	for seq := from; seq <= to; seq++ {
		require.True(t, bus.Publish(sequencedLog(seq, 1)))
	}
}

// requireClose reads the close with code and returns its reason.
func requireClose(t *testing.T, conn *websocket.Conn, code int) string {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(limitWithin)))
	_, data, err := conn.ReadMessage()
	var closed *websocket.CloseError
	require.True(t, errors.As(err, &closed), "a close, not %v %s", err, data)
	require.Equal(t, code, closed.Code)
	return closed.Text
}

// TestBatchOffKeepsTheMessages: without batchIntervalMs, or with 0, the
// frames are byte for byte those of before batching.
func TestBatchOffKeepsTheMessages(t *testing.T) {
	bus, sub, srv, _ := newBatchServer(t, 64)
	var seq uint64 // the bus drops a sequence it delivered
	for name, payload := range map[string]any{
		"none": nil, "empty": map[string]any{}, "string": "x", "array": []int{1},
		"interval 0":   map[string]any{"batchIntervalMs": 0},
		"0 and size":   map[string]any{"batchIntervalMs": 0, "maxBatchSize": 1},
		"size only":    map[string]any{"maxBatchSize": 5},
		"other member": map[string]any{"authorization": 7, "batchintervalms": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			conn, ack := dialBatch(t, srv.URL, payload)
			require.Equal(t, `{"type":"connection_ack"}`, string(ack))
			subscribeOnBatch(t, conn, "b", `subscription { newBlock { number } }`, nil)
			waitSubscriptions(t, sub, 1)
			seq++
			ev := &events.BlockEvent{Number: 9, Hash: common.Hash{9}, TxCount: 2, CreatedAt: time.Unix(1700000000, 0)}
			ev.SetSequence(seq)
			require.True(t, bus.Publish(ev))
			next := `{"id":"b","type":"next","payload":{"data":{"newBlock":{"hash":"` + common.Hash{9}.Hex() +
				`","number":9,"timestamp":1700000000,"transactionCount":2}},"extensions":{"sequence":` + strconv.FormatUint(seq, 10) + `}}}`
			require.Equal(t, next, string(readRaw(t, conn)))
			require.NoError(t, conn.Close())
			waitSubscriptions(t, sub, 0)
		})
	}
}

// TestBatchSizeDefault: an interval without a size takes the largest.
func TestBatchSizeDefault(t *testing.T) {
	_, _, srv, _ := newBatchServer(t, 16)
	_, ack := dialBatch(t, srv.URL, map[string]any{"batchIntervalMs": 250, "extra": true})
	require.JSONEq(t, `{"type":"connection_ack","payload":{"batchIntervalMs":250,"maxBatchSize":200}}`, string(ack))
}

// TestBatchRefusedValues: a value out of range or of the wrong type closes
// the connection and names the field, in either delivery.
func TestBatchRefusedValues(t *testing.T) {
	for _, d := range deliveries {
		_, _, srv := newLimitServer(t, d.direct, zap.NewNop())
		for field, values := range map[string][]any{
			"batchIntervalMs": {-1, 251, 1.5, "10", nil, true, []int{1}},
			"maxBatchSize":    {0, -1, 201, 2.5, "3", nil, map[string]any{}},
		} {
			for _, value := range values {
				t.Run(fmt.Sprintf("%s/%s=%v", d.name, field, value), func(t *testing.T) {
					conn := dialWS(t, srv.URL)
					require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init", "payload": map[string]any{field: value}}))
					require.Contains(t, requireClose(t, conn, 4400), field)
				})
			}
		}
	}
}

// TestBatchSecondInit: a later connection_init is acknowledged and changes
// nothing, whatever it asks for.
func TestBatchSecondInit(t *testing.T) {
	bus, sub, srv, _ := newBatchServer(t, 16)
	again := func(conn *websocket.Conn, payload any) []byte {
		require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init", "payload": payload}))
		return readRaw(t, conn)
	}
	on := batching(t, srv.URL, 1)
	const first = `{"type":"connection_ack","payload":{"batchIntervalMs":100,"maxBatchSize":1}}`
	require.JSONEq(t, first, string(again(on, map[string]any{"batchIntervalMs": 0})))
	require.JSONEq(t, first, string(again(on, map[string]any{"batchIntervalMs": 999})))
	off, _ := dialBatch(t, srv.URL, nil)
	require.Equal(t, `{"type":"connection_ack"}`, string(again(off, map[string]any{"batchIntervalMs": 10})))
	require.Equal(t, `{"type":"connection_ack"}`, string(again(off, map[string]any{"batchIntervalMs": -1})))

	subscribeOnBatch(t, on, "l", logsQuery, nil)
	subscribeOnBatch(t, off, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 2)
	publishLogs(t, bus, 1, 1)
	require.Len(t, readBatch(t, on), 1)
	require.Equal(t, "next", readObject(t, off).Type)
}

// TestBatchInterval: a held message is written when the interval since it was
// held ends, in an array of one.
func TestBatchInterval(t *testing.T) {
	bus, sub, srv, timers := newBatchServer(t, 16)
	conn := batching(t, srv.URL, 10)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)
	for seq := uint64(1); seq <= 2; seq++ {
		publishLogs(t, bus, seq, seq)
		timer := timers.running(t)
		require.Equal(t, 100*time.Millisecond, timer.d)
		timer.fire <- time.Time{}
		require.Equal(t, []uint64{seq}, sequences(t, readBatch(t, conn)))
	}
}

// TestBatchRealTimer: the server's own timer writes a batch.
func TestBatchRealTimer(t *testing.T) {
	bus, sub, srv := newEngineServer(t, 16)
	t.Cleanup(sub.Close)
	conn, _ := dialBatch(t, srv.URL, map[string]any{"batchIntervalMs": 1})
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)
	publishLogs(t, bus, 1, 1)
	require.Equal(t, []uint64{1}, sequences(t, readBatch(t, conn)))
}

// TestBatchResume: a resumed subscription is split into arrays of at most
// the size, then goes on with live events, each sequence once and in order.
func TestBatchResume(t *testing.T) {
	ob := newHeldOutbox(5, 1<<30)
	timers := make(manualTimers, 4096)
	bus, sub, url := newCatchUpServer(t, ob, func(s *SubscriptionServer) { s.newBatchTimer = timers.start })
	conn := batching(t, url, 2)
	subscribeOnBatch(t, conn, "b", newBlockQuery, map[string]any{"fromSequence": 1})
	require.Equal(t, []uint64{1, 2}, sequences(t, readBatch(t, conn)))
	require.Equal(t, []uint64{3, 4}, sequences(t, readBatch(t, conn)))
	held := timers.running(t)
	waitSubscriptions(t, sub, 1)
	for seq := uint64(5); seq <= 6; seq++ { // 5 was read from the outbox already
		ev := &events.BlockEvent{Number: seq}
		ev.SetSequence(seq)
		require.True(t, bus.Publish(ev))
	}
	require.Equal(t, []uint64{5, 6}, sequences(t, readBatch(t, conn)))
	require.True(t, held.stopped.Load(), "a full batch stops its timer")
}

// TestBatchBeforeOtherMessages: every held message is written before a
// message that is not "next".
func TestBatchBeforeOtherMessages(t *testing.T) {
	bus, sub, srv, timers := newBatchServer(t, 16)
	conn := batching(t, srv.URL, 10)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)

	publishLogs(t, bus, 1, 1)
	timers.running(t)
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
	require.Equal(t, []uint64{1}, sequences(t, readBatch(t, conn)))
	require.Equal(t, "pong", readObject(t, conn).Type)

	publishLogs(t, bus, 2, 2)
	timers.running(t)
	subscribeOnBatch(t, conn, "bad", "subscription { nothing }", nil)
	require.Equal(t, []uint64{2}, sequences(t, readBatch(t, conn)))
	require.Equal(t, "error", readObject(t, conn).Type)
}

// TestBatchCompletedSubscription: held messages of a completed subscription
// are dropped, also when its id is in use again.
func TestBatchCompletedSubscription(t *testing.T) {
	bus, sub, srv, timers := newBatchServer(t, 16)
	conn := batching(t, srv.URL, 10)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)
	publishLogs(t, bus, 1, 1)
	timers.running(t)

	require.NoError(t, conn.WriteJSON(map[string]any{"id": "l", "type": "complete"}))
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
	require.Equal(t, "pong", readObject(t, conn).Type, "neither the old message nor an empty array")

	publishLogs(t, bus, 2, 2)
	timers.running(t).fire <- time.Time{}
	require.Equal(t, []uint64{2}, sequences(t, readBatch(t, conn)))
}

// TestBatchEndedSubscription: the messages of a subscription that ends by
// itself are written before its error.
func TestBatchEndedSubscription(t *testing.T) {
	ob := newHeldOutbox(600, 256)
	timers := make(manualTimers, 4096)
	_, _, url := newCatchUpServer(t, ob, func(s *SubscriptionServer) { s.newBatchTimer = timers.start })
	conn := batching(t, url, 200)
	subscribeOnBatch(t, conn, "a", newBlockQuery, map[string]any{"fromSequence": 1})
	first := sequences(t, readBatch(t, conn))
	require.Len(t, first, 200)
	require.Equal(t, uint64(200), first[199])

	require.Eventually(t, func() bool { held, _ := ob.counts(); return held == 1 }, limitWithin, time.Millisecond)
	ob.mu.Lock()
	ob.pruned = 400
	ob.mu.Unlock()
	close(ob.release)
	rest := sequences(t, readBatch(t, conn))
	require.Len(t, rest, 56)
	require.Equal(t, uint64(256), rest[55])
	code, _ := readErrorCode(t, conn)
	require.Equal(t, "SEQUENCE_TOO_OLD", code)
}

// requireSlow reads the error and the close of a connection disconnected as
// too slow and returns resumeFrom.
func requireSlow(t *testing.T, m wsMsg) uint64 {
	t.Helper()
	require.Equal(t, "error", m.Type)
	var errs []struct {
		Extensions struct {
			Code       string `json:"code"`
			ResumeFrom uint64 `json:"resumeFrom"`
		} `json:"extensions"`
	}
	require.NoError(t, json.Unmarshal(m.Payload, &errs))
	require.Equal(t, "SLOW_SUBSCRIBER", errs[0].Extensions.Code)
	return errs[0].Extensions.ResumeFrom
}

// TestBatchHeldBeforeSlowSubscriber: held messages are written before the
// disconnect, so resumeFrom is the sequence after the last one.
func TestBatchHeldBeforeSlowSubscriber(t *testing.T) {
	bus, sub, srv, timers := newBatchServer(t, 16)
	conn := batching(t, srv.URL, 10)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)
	publishLogs(t, bus, 1, 1)
	held := timers.running(t)
	publishLogs(t, bus, 9, 9) // events 2..8 were lost before the engine
	require.Equal(t, []uint64{1}, sequences(t, readBatch(t, conn)))
	require.Equal(t, uint64(2), requireSlow(t, readObject(t, conn)))
	requireClose(t, conn, websocket.ClosePolicyViolation)
	require.True(t, held.stopped.Load())
}

// TestBatchSlowSubscriber: a batching client that stops reading is
// disconnected, with resumeFrom after the last message it received.
func TestBatchSlowSubscriber(t *testing.T) {
	bus, sub, srv, _ := newBatchServer(t, 8)
	conn := batching(t, srv.URL, 4)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)
	e := sub.subscriptionEngine()
	var published uint64
	require.Eventually(t, func() bool {
		published++
		bus.Publish(sequencedLog(published, 32<<10))
		return e.Stats().SlowDisconnects > 0
	}, limitWithin, time.Millisecond)

	var got []uint64
	for {
		data := readRaw(t, conn)
		if data[0] != '[' {
			var m wsMsg
			require.NoError(t, json.Unmarshal(data, &m))
			require.NotEmpty(t, got)
			require.Equal(t, got[len(got)-1]+1, requireSlow(t, m))
			break
		}
		var msgs []wsMsg
		require.NoError(t, json.Unmarshal(data, &msgs))
		require.LessOrEqual(t, len(msgs), 4)
		got = append(got, sequences(t, msgs)...)
	}
	for i, seq := range got {
		require.Equal(t, uint64(i+1), seq)
	}
	requireClose(t, conn, websocket.ClosePolicyViolation)
}

// TestBatchServerClose: a server that stops writes the held messages before
// its close, and leaves no timer or goroutine.
func TestBatchServerClose(t *testing.T) {
	bus, sub, srv, timers := newBatchServer(t, 16)
	sub.stopEngine()
	before := goleak.IgnoreCurrent()
	conn := batching(t, srv.URL, 10)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)
	publishLogs(t, bus, 1, 1)
	held := timers.running(t)
	sub.Close()
	require.Equal(t, []uint64{1}, sequences(t, readBatch(t, conn)))
	requireClose(t, conn, websocket.CloseGoingAway)
	require.True(t, held.stopped.Load())
	require.NoError(t, conn.Close())
	requireNoNewGoroutines(t, before)
}

// TestBatchClientGone: a connection its client ends while messages are held
// stops its timer.
func TestBatchClientGone(t *testing.T) {
	bus, sub, srv, timers := newBatchServer(t, 16)
	conn := batching(t, srv.URL, 10)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 1)
	publishLogs(t, bus, 1, 1)
	held := timers.running(t)
	require.NoError(t, conn.Close())
	require.Eventually(t, held.stopped.Load, limitWithin, time.Millisecond)
}

// TestBatchKeepsReorgOrder: the reorg event and the removed logs after it
// keep their order inside and across arrays.
func TestBatchKeepsReorgOrder(t *testing.T) {
	bus, sub, srv, _ := newBatchServer(t, 16)
	conn := batching(t, srv.URL, 2)
	subscribeOnBatch(t, conn, "r", `subscription { reorg { id } }`, nil)
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscriptions(t, sub, 2)
	reorg := &events.ReorgEvent{Seq: 1, ForkNumber: 10, OldHead: 12}
	reorg.SetSequence(1)
	require.True(t, bus.Publish(reorg))
	for seq := uint64(2); seq <= 4; seq++ {
		ev := events.NewLogEvent(&types.Log{Index: uint(seq), Removed: true})
		ev.SetSequence(seq)
		require.True(t, bus.Publish(ev))
	}
	first, second := readBatch(t, conn), readBatch(t, conn)
	require.Equal(t, []uint64{1, 2}, sequences(t, first))
	require.Equal(t, []uint64{3, 4}, sequences(t, second))
	require.Equal(t, "r", first[0].ID)
	for _, m := range append(first[1:], second...) {
		require.Equal(t, "l", m.ID)
		require.Contains(t, string(m.Payload), `"removed":true`)
	}
}

// TestBatchDirectDelivery: without the subscription engine the values are
// checked but not applied: a plain acknowledgement and one message per frame.
func TestBatchDirectDelivery(t *testing.T) {
	bus, sub, srv := newLimitServer(t, true, zap.NewNop())
	conn, ack := dialBatch(t, srv.URL, map[string]any{"batchIntervalMs": 100, "maxBatchSize": 10})
	require.Equal(t, `{"type":"connection_ack"}`, string(ack))
	subscribeOnBatch(t, conn, "l", logsQuery, nil)
	waitSubscribed(t, sub, bus, 1)
	publishLogs(t, bus, 1, 1)
	require.Equal(t, "next", readObject(t, conn).Type)
}

// idleClient is a connection of sub without its pumps, so that the test
// decides what is written when, and the client's end of it.
func idleClient(t *testing.T, sub *SubscriptionServer, queue int) (*subscriptionClient, *websocket.Conn) {
	t.Helper()
	conns := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := sub.upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		conns <- conn
	}))
	t.Cleanup(srv.Close)
	peer := dialWS(t, srv.URL)
	conn := <-conns
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	c := &subscriptionClient{server: sub, conn: conn, send: make(chan []byte, queue), subscriptions: map[string]*clientSubscription{},
		logger: zap.NewNop(), ctx: ctx, cancel: cancel, connID: "test", stream: sub.subscriptionEngine().Connect()}
	t.Cleanup(c.cleanup)
	return c, peer
}

// waitQueued waits until the engine queued n frames in all. The count of
// published events moves before their frames are queued.
func waitQueued(t *testing.T, sub *SubscriptionServer, n uint64) {
	t.Helper()
	require.Eventually(t, func() bool { return sub.subscriptionEngine().Stats().Frames == n }, limitWithin, time.Millisecond)
}

// TestBatchAckBeforeFrames: frames that are ready before the acknowledgement
// was written do not precede it, and are batched.
func TestBatchAckBeforeFrames(t *testing.T) {
	bus, sub, _, _ := newBatchServer(t, 16)
	c, peer := idleClient(t, sub, 16)
	c.handleMessage([]byte(`{"type":"connection_init","payload":{"batchIntervalMs":100,"maxBatchSize":2}}`))
	c.handleMessage([]byte(`{"id":"l","type":"subscribe","payload":{"query":"` + logsQuery + `"}}`))
	publishLogs(t, bus, 1, 2)
	waitQueued(t, sub, 2)

	require.True(t, c.writeFrames(&frameWriter{}, &batcher{}, nil))
	require.Equal(t, "connection_ack", readObject(t, peer).Type)
	require.Equal(t, []uint64{1, 2}, sequences(t, readBatch(t, peer)))
}

// TestBatchAckDropped: a connection whose acknowledgement found the queue full
// does not batch, and a later acknowledgement does not say it does.
func TestBatchAckDropped(t *testing.T) {
	_, sub, _, _ := newBatchServer(t, 16)
	c, _ := idleClient(t, sub, 1)
	c.handleMessage([]byte(`{"type":"ping"}`))
	const init = `{"type":"connection_init","payload":{"batchIntervalMs":100}}`
	c.handleMessage([]byte(init))
	require.JSONEq(t, `{"type":"pong"}`, string(<-c.send))
	c.handleMessage([]byte(init))
	require.Equal(t, `{"type":"connection_ack"}`, string(<-c.send))
	require.Nil(t, c.batch.Load())
}

// TestBatchIntervalStartsAtTheFirstMessage: messages held later do not
// prolong the interval.
func TestBatchIntervalStartsAtTheFirstMessage(t *testing.T) {
	bus, sub, _, timers := newBatchServer(t, 16)
	c, peer := idleClient(t, sub, 16)
	c.handleMessage([]byte(`{"type":"connection_init","payload":{"batchIntervalMs":100}}`))
	c.handleMessage([]byte(`{"id":"l","type":"subscribe","payload":{"query":"` + logsQuery + `"}}`))
	w, b := &frameWriter{}, &batcher{}
	for seq := uint64(1); seq <= 3; seq++ {
		publishLogs(t, bus, seq, seq)
		waitQueued(t, sub, seq)
		require.True(t, c.writeFrames(w, b, nil))
	}
	require.Len(t, timers, 1)
	require.True(t, c.flush(w, b, writeWait))
	require.Equal(t, "connection_ack", readObject(t, peer).Type)
	require.Equal(t, []uint64{1, 2, 3}, sequences(t, readBatch(t, peer)))
}
