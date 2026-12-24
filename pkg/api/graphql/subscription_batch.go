package graphql

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/0xmhha/indexer-go/pkg/stream"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// Message batching: a client that names batchIntervalMs in the payload of
// connection_init receives its "next" messages as JSON arrays, one array per
// text frame, in the order they would have been sent one by one. Every other
// message stays an object, and the messages held for an array are written
// before it, so the client sees the order it would see without batching.

const (
	batchIntervalField = "batchIntervalMs"
	batchSizeField     = "maxBatchSize"

	maxBatchIntervalMs = 250
	maxBatchMessages   = 200
	// closeInvalidMessage is the close code of the graphql-ws protocol for a
	// message the server does not accept.
	closeInvalidMessage = 4400
)

// batchSettings are the batching values of a connection, as acknowledged.
// The zero value is a connection without batching.
type batchSettings struct {
	IntervalMs int `json:"batchIntervalMs"`
	MaxSize    int `json:"maxBatchSize"`
}

// parseBatchSettings reads the batching fields of a connection_init payload.
// A payload that is not an object, and every other member of one, is
// ignored. An error names the refused field and is short enough for the
// reason of a close frame.
func parseBatchSettings(payload json.RawMessage) (batchSettings, error) {
	var members map[string]json.RawMessage
	if json.Unmarshal(payload, &members) != nil {
		return batchSettings{}, nil
	}
	field := func(name string, lowest, highest, absent int) (int, error) {
		raw, ok := members[name]
		if !ok {
			return absent, nil
		}
		n, err := strconv.Atoi(string(raw))
		if err != nil || n < lowest || n > highest {
			return 0, fmt.Errorf("%s must be an integer from %d to %d", name, lowest, highest)
		}
		return n, nil
	}
	interval, err := field(batchIntervalField, 0, maxBatchIntervalMs, 0)
	if err != nil {
		return batchSettings{}, err
	}
	size, err := field(batchSizeField, 1, maxBatchMessages, maxBatchMessages)
	if err != nil {
		return batchSettings{}, err
	}
	if interval == 0 {
		return batchSettings{}, nil
	}
	return batchSettings{IntervalMs: interval, MaxSize: size}, nil
}

// handleInit answers connection_init. The first one fixes the batching
// settings and the payload format; a later one is acknowledged again and changes nothing. It is
// called by readPump only.
func (c *subscriptionClient) handleInit(payload json.RawMessage) {
	if !c.initialized {
		settings, err := parseBatchSettings(payload)
		if err != nil {
			c.refuseInit(err)
			return
		}
		graphqlPayload, err := parsePayloadFormat(payload)
		if err == nil && graphqlPayload && c.server.handler == nil {
			err = errPayloadFormatUnavailable
		}
		if err != nil {
			c.refuseInit(err)
			return
		}
		c.initialized, c.graphqlPayload = true, graphqlPayload
		// Direct delivery (no stream) sends message by message, so it
		// acknowledges without batching.
		if settings.MaxSize > 0 && c.stream != nil {
			c.batch.Store(&settings)
			// The nil message stands for the acknowledgement in the queue of
			// messages: writePump starts batching where it writes it.
			if !c.enqueue(nil) {
				// The client gets no acknowledgement, and later ones must not
				// promise batches.
				c.batch.Store(nil)
				c.logger.Warn("send buffer full, dropping message", zap.String("type", "connection_ack"))
			}
			return
		}
	}
	c.sendMessage(c.ackMessage())
}

// ackPayload is the payload of a connection_ack: the options in effect.
type ackPayload struct {
	*batchSettings
	PayloadFormat string `json:"payloadFormat,omitempty"`
}

// ackMessage is the connection_ack, with the options the connection asked
// for and has.
func (c *subscriptionClient) ackMessage() wsMessage {
	ack := wsMessage{Type: "connection_ack"}
	options := ackPayload{batchSettings: c.batch.Load()}
	if c.graphqlPayload {
		options.PayloadFormat = payloadFormatGraphQL
	}
	if options.batchSettings != nil || options.PayloadFormat != "" {
		ack.Payload, _ = json.Marshal(options) // integers and a constant
	}
	return ack
}

// refuseInit closes a connection whose connection_init asked for an option
// the server does not accept.
func (c *subscriptionClient) refuseInit(err error) {
	c.logger.Info("refusing connection_init", zap.String("conn", c.connID), zap.Error(err))
	_ = c.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(closeInvalidMessage, err.Error()),
		time.Now().Add(disconnectWait))
	_ = c.conn.Close()
}

// batchTimer is the running interval of a batch.
type batchTimer struct {
	expired <-chan time.Time
	stop    func() bool
}

// startBatchTimer starts a batch interval of d.
func (s *SubscriptionServer) startBatchTimer(d time.Duration) batchTimer {
	if s.newBatchTimer != nil {
		return s.newBatchTimer(d)
	}
	t := time.NewTimer(d)
	return batchTimer{expired: t.C, stop: t.Stop}
}

// batcher holds the frames of a batching connection until their array is
// written. It belongs to writePump.
type batcher struct {
	settings batchSettings // zero until batching starts
	held     []stream.Frame
	timer    batchTimer // zero while nothing is held
}

func (b *batcher) on() bool { return b.settings.MaxSize > 0 }

// stopTimer ends the interval of the held frames.
func (b *batcher) stopTimer() {
	if b.timer.stop != nil {
		b.timer.stop()
	}
	b.timer = batchTimer{}
}

// writeQueued writes a message queued by sendMessage or the batching
// acknowledgement (nil), after the held frames.
func (c *subscriptionClient) writeQueued(w *frameWriter, b *batcher, message []byte) bool {
	if message == nil {
		settings := c.batch.Load()
		b.settings = *settings
		message, _ = json.Marshal(c.ackMessage())
	} else if !c.flush(w, b, writeWait) {
		return false
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return c.conn.WriteMessage(websocket.TextMessage, message) == nil
}

// startBatching writes the queued messages up to the batching
// acknowledgement when it was not written yet: frames of subscriptions made
// after connection_init must not precede it.
func (c *subscriptionClient) startBatching(w *frameWriter, b *batcher) bool {
	for !b.on() && c.batch.Load() != nil {
		select {
		case message := <-c.send:
			if !c.writeQueued(w, b, message) {
				return false
			}
		default:
			return true // only subscriptions made before connection_init
		}
	}
	return true
}

// hold adds a frame to the batch and writes the batch when it is full.
func (c *subscriptionClient) hold(w *frameWriter, b *batcher, f stream.Frame) bool {
	b.held = append(b.held, f)
	if len(b.held) >= b.settings.MaxSize {
		return c.flush(w, b, writeWait)
	}
	if b.timer.expired == nil {
		b.timer = c.server.startBatchTimer(time.Duration(b.settings.IntervalMs) * time.Millisecond)
	}
	return true
}

// flush writes the held frames as one array, leaving out those of
// subscriptions the client completed since (their id may be in use again).
func (c *subscriptionClient) flush(w *frameWriter, b *batcher, wait time.Duration) bool {
	if len(b.held) == 0 {
		return true
	}
	b.stopTimer()
	size := 1
	for _, f := range b.held {
		size += len(f.Payload) + len(f.Sub) + 40 // the message around the payload
	}
	array := append(make([]byte, 0, size), '[')
	c.mu.RLock()
	for _, f := range b.held {
		if sub, ok := c.subscriptions[f.Sub]; !ok || sub != f.Tag {
			continue
		}
		if len(array) > 1 {
			array = append(array, ',')
		}
		array = append(array, w.next(f)...)
	}
	c.mu.RUnlock()
	clear(b.held) // release the payloads
	b.held = b.held[:0]
	if len(array) == 1 {
		return true
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(wait))
	return c.conn.WriteMessage(websocket.TextMessage, append(array, ']')) == nil
}
