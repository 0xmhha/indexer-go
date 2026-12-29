package graphql

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/internal/recovered"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/stream"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

const (
	// WebSocket configuration
	writeWait = 10 * time.Second
	// defaultPongWait is how long a keep-alive connection may stay silent
	// (no pong, no message) before it is closed; pings go out every 9/10
	// of it.
	defaultPongWait = 60 * time.Second
	maxMessageSize  = 4096
	// closeInitTimeout is the close code of the graphql-ws protocol for a
	// connection_init that did not arrive in time.
	closeInitTimeout = 4408
)

// SubscriptionServer handles GraphQL subscriptions over WebSocket.
//
// Events reach the connections through a subscription engine
// (stream.Engine, refactoring plan R3-3) that holds the server's only
// event bus subscription: it encodes each event once per subscription
// kind, queues it for the connections whose subscriptions match, and
// disconnects a connection whose queue is full with the sequence to
// resubscribe from. SetDirect(true) restores the former delivery, a bus
// subscription and an encoding per client subscription, events dropped when
// a buffer is full.
type SubscriptionServer struct {
	eventBus        *events.EventBus
	logger          *zap.Logger
	upgrader        websocket.Upgrader
	enableKeepAlive bool
	direct          bool
	// pongWait overrides defaultPongWait (tests).
	pongWait time.Duration
	// connLimit and maxSubscriptions are set by SetLimits.
	connLimit        *ConnectionLimit
	maxSubscriptions int
	// initTimeout is set by SetInitTimeout, catchUpReads by SetCatchUpReads
	// (guarded by engineMu).
	initTimeout  time.Duration
	catchUpReads int
	// readWait overrides stream.DefaultReadWait (tests).
	readWait time.Duration
	// newBatchTimer overrides the timer of batch intervals (tests).
	newBatchTimer func(time.Duration) batchTimer
	// frameWait overrides writeWait for the messages of the format (tests).
	frameWait time.Duration
	// renders runs the reads and executions of the format.
	renders renderGroup
	// handler is set by SetHandler: the schema of connections with
	// payloadFormat "graphql".
	handler *Handler

	engineMu sync.Mutex
	closed   bool // set by Close: no engine starts and no connection is served
	// clients are the open connections, of either delivery.
	clients   map[*subscriptionClient]struct{}
	engine    *stream.Engine
	engineBus *events.EventBus
	engineSub events.SubscriptionID
	outbox    stream.Outbox
}

// SetOutbox sets the outbox of the chain whose events the server delivers,
// so subscriptions can resume from a sequence (the fromSequence variable,
// refactoring plan R3-4). Without one, fromSequence is refused.
func (s *SubscriptionServer) SetOutbox(ob stream.Outbox) {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	s.outbox = ob
	if s.engine != nil {
		s.engine.SetOutbox(ob)
	}
}

// SetHandler gives the server the schema that connections with
// payloadFormat "graphql" are validated against and executed with; without
// one they are refused. Call it before serving.
func (s *SubscriptionServer) SetHandler(h *Handler) {
	s.handler = h
}

// SetCheckOrigin sets the check of the Origin header of upgrade requests
// (api.allowed_origins); every origin is allowed until it is set. Call it
// before serving.
func (s *SubscriptionServer) SetCheckOrigin(check func(r *http.Request) bool) {
	s.upgrader.CheckOrigin = check
}

// SetLimits bounds the server's connections and each connection's running
// subscriptions (0: no bound). Servers given the same ConnectionLimit count
// their connections together, per client too. An upgrade request over a
// limit is answered with 429; a subscription over it gets an error for its id.
// Call it before serving.
func (s *SubscriptionServer) SetLimits(connections *ConnectionLimit, subscriptionsPerConnection int) {
	s.connLimit = connections
	s.maxSubscriptions = subscriptionsPerConnection
}

// SetCatchUpReads bounds the outbox reads that resuming subscriptions run at
// a time (0: stream.DefaultMaxCatchUpReads).
func (s *SubscriptionServer) SetCatchUpReads(n int) {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	s.catchUpReads = n
	if s.engine != nil {
		s.engine.SetMaxCatchUpReads(n)
	}
}

// SetInitTimeout closes connections that send no connection_init within d
// with code 4408 (0: they may stay without one). Call it before serving.
func (s *SubscriptionServer) SetInitTimeout(d time.Duration) {
	s.initTimeout = d
}

// SetDirect selects the former delivery (true): a bus subscription per
// client subscription. It is the switch back from the subscription engine
// (api.subscription_engine: false). Connections opened before keep the
// delivery they started with.
func (s *SubscriptionServer) SetDirect(direct bool) {
	s.engineMu.Lock()
	s.direct = direct
	s.engineMu.Unlock()
	if direct {
		s.stopEngine()
	} else {
		s.subscriptionEngine()
	}
}

// builtinSubscriptions are the subscription kinds of the schema and the
// event types they listen to.
var builtinSubscriptions = map[string]events.EventType{
	"newBlock":               events.EventTypeBlock,
	"newTransaction":         events.EventTypeTransaction,
	"newPendingTransactions": events.EventTypeTransaction,
	"logs":                   events.EventTypeLog,
	"chainConfig":            events.EventTypeChainConfig,
	"validatorSet":           events.EventTypeValidatorSet,
	"reorg":                  events.EventTypeReorg,
}

// Fields of the subscription engine's keys (stream.Key).
const (
	keyAddress = iota + 1 // log address, or the contract of a sourced event
	keyEventName
	keyTxFrom
	keyTxTo
	keyTxParty // sender or recipient
	keyTopic0  // keyTopic0+i is log topic i; keep last
)

// subscriptionSelector returns how the engine selects a subscription's
// events: filter decides, and the keys of one of its conditions, all of
// which must hold, narrow the events it is asked about. The keys follow the
// event type as eventKeys does; a filter without a usable condition has
// none, and is asked about every event.
func subscriptionSelector(eventType events.EventType, filter *events.Filter) stream.Selector {
	if filter == nil {
		return stream.Selector{}
	}
	sel := stream.Selector{Match: filter.Match}
	addAddresses := func(field int, addresses []common.Address) {
		for _, a := range addresses {
			sel.Keys = append(sel.Keys, addressKey(field, a))
		}
	}
	switch eventType {
	case events.EventTypeLog:
		if len(filter.Addresses) > 0 {
			addAddresses(keyAddress, filter.Addresses)
			break
		}
		for i, topics := range filter.Topics {
			if len(topics) == 0 { // any topic at this position
				continue
			}
			for _, topic := range topics {
				sel.Keys = append(sel.Keys, topicKey(i, topic))
			}
			break
		}
	case events.EventTypeTransaction:
		switch {
		case len(filter.FromAddresses) > 0:
			addAddresses(keyTxFrom, filter.FromAddresses)
		case len(filter.ToAddresses) > 0:
			addAddresses(keyTxTo, filter.ToAddresses)
		default:
			addAddresses(keyTxParty, filter.Addresses)
		}
	default:
		if len(filter.Addresses) > 0 {
			addAddresses(keyAddress, filter.Addresses)
			break
		}
		names, _ := filter.CustomData["eventTypes"].([]string)
		for _, name := range names {
			sel.Keys = append(sel.Keys, stream.Key{Field: keyEventName, Value: name})
		}
	}
	return sel
}

func addressKey(field int, a common.Address) stream.Key {
	return stream.Key{Field: field, Value: string(a[:])}
}

func topicKey(position int, topic common.Hash) stream.Key {
	return stream.Key{Field: keyTopic0 + position, Value: string(topic[:])}
}

// eventKeys returns the key function of an event type: the keys
// subscriptionSelector may have given a subscription that matches an event.
// It returns false for an event of an unexpected kind, so that every
// subscription is asked about it.
func eventKeys(eventType events.EventType) stream.KeyFunc {
	switch eventType {
	case events.EventTypeLog:
		return logKeys
	case events.EventTypeTransaction:
		return transactionKeys
	default:
		return sourceKeys
	}
}

func logKeys(ev events.Event) ([]stream.Key, bool) {
	e, ok := ev.(*events.LogEvent)
	if !ok || e == nil || e.Log == nil {
		return nil, false
	}
	keys := []stream.Key{addressKey(keyAddress, e.Log.Address)}
	for i, topic := range e.Log.Topics {
		keys = append(keys, topicKey(i, topic))
	}
	return keys, true
}

func transactionKeys(ev events.Event) ([]stream.Key, bool) {
	e, ok := ev.(*events.TransactionEvent)
	if !ok || e == nil {
		return nil, false
	}
	keys := []stream.Key{addressKey(keyTxFrom, e.From), addressKey(keyTxParty, e.From)}
	if e.To != nil { // a contract creation has no recipient
		keys = append(keys, addressKey(keyTxTo, *e.To), addressKey(keyTxParty, *e.To))
	}
	return keys, true
}

func sourceKeys(ev events.Event) ([]stream.Key, bool) {
	e, ok := ev.(events.SourcedEvent)
	if !ok {
		return nil, false
	}
	if v := reflect.ValueOf(e); v.Kind() == reflect.Pointer && v.IsNil() {
		return nil, false
	}
	contract, name, _ := e.Source()
	return []stream.Key{addressKey(keyAddress, contract), {Field: keyEventName, Value: name}}, true
}

// engineBusBuffer is the size of the engine's event bus subscription. The
// engine never waits for connections, so it only buffers bursts.
const engineBusBuffer = 1 << 16

// subscriptionEngine returns the engine fed by the server's event bus,
// starting it when needed: the server starts it as soon as it has a bus, so
// replays (replayLast) cover the events before the first connection. It
// returns nil without a bus or in direct mode.
func (s *SubscriptionServer) subscriptionEngine() *stream.Engine {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	bus := s.eventBus
	if bus == nil || s.direct || s.closed {
		return nil
	}
	if s.engine != nil && s.engineBus == bus && !s.engine.Closed() {
		return s.engine
	}
	s.stopEngineLocked()
	e := stream.NewEngine(stream.EngineConfig{
		Buffer:          bus.SubscriberBufferSize(),
		MaxCatchUpReads: s.catchUpReads,
		ReadWait:        s.readWait,
		Logger:          s.logger,
	})
	e.SetOutbox(s.outbox)
	for name, eventType := range builtinSubscriptions {
		e.AddTopic(name, eventType, subscriptionEncoder(name))
		e.AddSharedTopic(graphqlTopic+name, eventType, sharedEncoder(name))
	}
	for _, name := range registeredSubscriptionNames() {
		spec, _ := registeredSubscription(name)
		e.AddTopic(name, spec.EventType, subscriptionEncoder(name))
		e.AddSharedTopic(graphqlTopic+name, spec.EventType, sharedEncoder(name))
	}
	for _, eventType := range e.EventTypes() {
		e.SetKeys(eventType, eventKeys(eventType))
	}
	id := events.SubscriptionID("graphql-engine/" + newConnID())
	// Every event type, not only the topics': the engine detects lost
	// events by gaps in the sequence, and events of a type without a topic
	// (dexMarket, for example) are part of it.
	sub := bus.Subscribe(id, []events.EventType{events.EventTypeAll}, nil, engineBusBuffer)
	if sub == nil {
		return nil // the bus is stopped
	}
	go func() {
		for ev := range sub.Channel {
			e.Publish(ev)
		}
		e.Close() // unsubscribed, or the bus stopped
	}()
	s.engine, s.engineBus, s.engineSub = e, bus, id
	return e
}

// Close stops the server's delivery and serves no new connection (503).
// The subscription engine stops, which closes its connections and ends its
// event bus subscription; connections of direct delivery (SetDirect(true))
// are told to close. It cancels the reads and executions of payloadFormat
// "graphql" and waits for them. It does not wait for the connections' goroutines: they
// end once the close is written. A write blocked on a client that stopped
// reading is given disconnectWait, or writeWait if it began just after Close.
// It is safe to call more than once.
func (s *SubscriptionServer) Close() {
	// No further message of the format is rendered, and what reads or
	// executes is cancelled, and waited for once the lock is released.
	s.renders.stop()
	defer s.renders.wait()
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.stopEngineLocked()
	for c := range s.clients {
		if c.stream == nil { // the engine closes its own
			close(c.shutdown)
		}
	}
}

// register records an open connection for Close; false when Close was
// called.
func (s *SubscriptionServer) register(c *subscriptionClient) bool {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.closed {
		return false
	}
	if s.clients == nil {
		s.clients = make(map[*subscriptionClient]struct{})
	}
	s.clients[c] = struct{}{}
	return true
}

// forget ends the server's record of a connection that ended and returns its
// slot of the connection limit.
func (s *SubscriptionServer) forget(c *subscriptionClient) {
	s.engineMu.Lock()
	delete(s.clients, c)
	s.engineMu.Unlock()
	s.connLimit.release(c.address)
}

// isClosed reports whether Close was called.
func (s *SubscriptionServer) isClosed() bool {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	return s.closed
}

// stopEngine stops the engine: its connections close and its bus
// subscription ends.
func (s *SubscriptionServer) stopEngine() {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	s.stopEngineLocked()
}

func (s *SubscriptionServer) stopEngineLocked() {
	if s.engine == nil {
		return
	}
	s.engineBus.Unsubscribe(s.engineSub)
	s.engine.Close()
	s.engine, s.engineBus, s.engineSub = nil, nil, ""
}

// subscriptionEncoder encodes an event as the payload of a "next" message
// of subscription kind subType: the GraphQL result, with the event's change
// stream sequence in extensions.sequence when it has one.
func subscriptionEncoder(subType string) stream.Encoder {
	return func(ev events.Event) ([]byte, bool) {
		value, ok := subscriptionValue(subType, ev)
		if !ok {
			return nil, false
		}
		result := map[string]interface{}{"data": map[string]interface{}{subType: value}}
		if seq := events.SequenceOf(ev); seq != 0 {
			result["extensions"] = map[string]interface{}{"sequence": seq}
		}
		data, err := json.Marshal(result)
		return data, err == nil
	}
}

// NewSubscriptionServer creates a new subscription server
func NewSubscriptionServer(eventBus *events.EventBus, logger *zap.Logger, enableKeepAlive bool) *SubscriptionServer {
	s := &SubscriptionServer{
		eventBus:        eventBus,
		logger:          logger,
		enableKeepAlive: enableKeepAlive,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			Subprotocols:    []string{"graphql-transport-ws"},
			CheckOrigin: func(r *http.Request) bool {
				return true // until SetCheckOrigin
			},
		},
	}
	s.subscriptionEngine()
	return s
}

// ServeHTTP handles WebSocket connections for GraphQL subscriptions
func (s *SubscriptionServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.logger.Info("WebSocket connection request received",
		zap.String("remote_addr", r.RemoteAddr),
		zap.String("origin", r.Header.Get("Origin")),
		zap.String("protocol", r.Header.Get("Sec-WebSocket-Protocol")),
	)

	// The slot is taken before the upgrade, so a connection over the limit
	// costs no upgrade; it is returned here unless readPump takes the
	// connection over.
	address := clientAddress(r)
	if !s.connLimit.acquire(address) {
		s.logger.Warn("Refusing a subscription connection over a connection limit",
			zap.String("remote_addr", r.RemoteAddr))
		refuseOverLimit(w)
		return
	}
	served := false
	defer func() {
		if !served {
			s.connLimit.release(address)
		}
	}()

	cw := &corkWriter{ResponseWriter: w}
	conn, err := s.upgrader.Upgrade(cw, r, nil)
	if err != nil {
		s.logger.Error("failed to upgrade connection",
			zap.Error(err),
			zap.String("remote_addr", r.RemoteAddr),
		)
		return
	}

	s.logger.Info("WebSocket connection established",
		zap.String("remote_addr", r.RemoteAddr),
		zap.String("subprotocol", conn.Subprotocol()),
	)

	// Note: context.Background() is correct here because WebSocket connections
	// outlive the HTTP request - r.Context() would cancel when the handler returns.
	ctx, cancel := context.WithCancel(context.Background())
	client := &subscriptionClient{
		// The request's values stay: the store reads of the format use the
		// reader the API reserved for the request.
		values:          context.WithoutCancel(r.Context()),
		server:          s,
		conn:            conn,
		cork:            cw.conn,
		send:            make(chan []byte, 256),
		subscriptions:   make(map[string]*clientSubscription),
		logger:          s.logger,
		ctx:             ctx,
		cancel:          cancel,
		enableKeepAlive: s.enableKeepAlive,
		pongWait:        s.keepAliveWait(),
		connID:          newConnID(),
		shutdown:        make(chan struct{}),
		address:         address,
	}
	if e := s.subscriptionEngine(); e != nil {
		// An engine closed after it was returned fails the connection
		// itself (Engine.Connect).
		client.stream = e.Connect()
	}
	if !s.register(client) {
		// Close ended while this connection upgraded: nothing will close it
		// later, so refuse it now.
		cancel()
		if client.stream != nil {
			client.stream.Close()
		}
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"),
			time.Now().Add(time.Second))
		_ = conn.Close()
		return
	}

	served = true
	if d := s.initTimeout; d > 0 {
		client.initTimer = time.AfterFunc(d, client.closeUninitialized)
	}
	go client.writePump()
	go client.readPump()
}

// clientAddress is the address the per-client connection limit counts: the
// one the ClientIP middleware put in the request's context, or else the
// connection's peer.
func clientAddress(r *http.Request) string {
	if addr, ok := apimiddleware.ClientAddrFrom(r.Context()); ok {
		return addr
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// closeUninitialized closes a connection that sent no connection_init in
// time.
func (c *subscriptionClient) closeUninitialized() {
	c.logger.Info("closing a connection without connection_init", zap.String("conn", c.connID))
	_ = c.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(closeInitTimeout, "Connection initialisation timeout"),
		time.Now().Add(disconnectWait))
	_ = c.conn.Close()
}

// stopInitTimer disarms the init timeout, if any.
func (c *subscriptionClient) stopInitTimer() {
	if c.initTimer != nil {
		c.initTimer.Stop()
	}
}

// keepAliveWait is the silence after which a keep-alive connection closes.
func (s *SubscriptionServer) keepAliveWait() time.Duration {
	if s.pongWait > 0 {
		return s.pongWait
	}
	return defaultPongWait
}

// pingPeriod is how often a keep-alive connection is pinged: before its
// read deadline passes.
func (c *subscriptionClient) pingPeriod() time.Duration { return c.pongWait * 9 / 10 }

// subscriptionClient represents a WebSocket client for subscriptions
type subscriptionClient struct {
	server          *SubscriptionServer
	conn            *websocket.Conn
	cork            *corkConn // conn's network connection; nil if not hijacked through corkWriter
	send            chan []byte
	subscriptions   map[string]*clientSubscription // id -> subscription
	mu              sync.RWMutex
	logger          *zap.Logger
	ctx             context.Context
	cancel          context.CancelFunc
	values          context.Context // of the upgrade request, never ended
	enableKeepAlive bool
	pongWait        time.Duration // silence after which a keep-alive connection is closed
	// connID scopes client-chosen subscription ids on the shared event bus,
	// so two connections using the same id ("1") do not collide.
	connID string
	// stream is the connection's place in the subscription engine (nil for
	// direct delivery); writePump writes its frames.
	stream *stream.Conn
	// shutdown is closed by the server's Close for a connection of direct
	// delivery.
	shutdown chan struct{}
	// address is the client address counted by the connection limit.
	address string
	// initTimer closes the connection unless connection_init arrives first;
	// nil without a timeout.
	initTimer *time.Timer
	// panicked is set before a connection is closed for a panic.
	panicked atomic.Bool
	// initialized is set by the first connection_init (readPump only).
	initialized bool
	// batch is set when the connection batches its "next" messages.
	batch atomic.Pointer[batchSettings]
	// graphqlPayload is set by connection_init (payloadFormat "graphql")
	// before the acknowledgement is queued.
	graphqlPayload bool
	// The warned flags limit the warnings about the documents of a plain
	// connection to one each (readPump only).
	warnedOperation, warnedRootFields, warnedUnreadable bool
}

// busID returns the event bus id for a client subscription id.
func (c *subscriptionClient) busID(id string) events.SubscriptionID {
	return events.SubscriptionID(c.connID + "/" + id)
}

func newConnID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// clientSubscription holds subscription state
type clientSubscription struct {
	id         string
	subType    string
	eventSub   *events.Subscription
	cancelFunc context.CancelFunc
	// replaced is closed when the id is subscribed again (direct delivery).
	replaced chan struct{}
	// plan is set on a connection with payloadFormat "graphql": its "next"
	// messages are executions of the subscription's document. ctx then ends
	// with the subscription.
	plan *subscriptionPlan
	ctx  context.Context
}

// GraphQL over WebSocket protocol messages
type wsMessage struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type subscribePayload struct {
	Query         string                 `json:"query"`
	Variables     map[string]interface{} `json:"variables,omitempty"`
	OperationName string                 `json:"operationName,omitempty"`
}

// readPump reads messages from the WebSocket connection
func (c *subscriptionClient) readPump() {
	defer func() {
		c.logger.Info("WebSocket connection closing")
		c.stopInitTimer()
		c.cleanup()
		_ = c.conn.Close()
		c.server.forget(c)
	}()

	c.conn.SetReadLimit(maxMessageSize)
	// A read deadline is only meaningful when the server pings: pongs extend
	// it. Without keep-alive an idle subscriber would be dropped after
	// pongWait even though it is healthy.
	if c.enableKeepAlive {
		_ = c.conn.SetReadDeadline(time.Now().Add(c.pongWait))
		c.conn.SetPongHandler(func(string) error {
			c.logger.Debug("received pong message")
			return c.conn.SetReadDeadline(time.Now().Add(c.pongWait))
		})
	}

	for {
		_, message, err := c.conn.ReadMessage()
		if err != nil {
			// After a panic the client's answer to the close frame is no
			// further failure.
			if !c.panicked.Load() &&
				websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				c.logger.Error("websocket read error", zap.Error(err))
			} else {
				c.logger.Info("websocket connection closed", zap.Error(err))
			}
			break
		}

		c.logger.Debug("received message", zap.String("message", string(message)))
		if err := recovered.Call(func() error {
			c.handleMessage(message)
			return nil
		}); err != nil {
			c.closeOnPanic("handling a message panicked", err)
			break
		}
	}
}

// panicCloseReason is the reason of the close frame of a connection one of
// whose goroutines panicked.
const panicCloseReason = "internal error"

// closeOnPanic logs a panic of one of the connection's goroutines and closes
// the connection with code 1011. readPump then fails to read and cleans up.
// No request's recovery covers these goroutines.
func (c *subscriptionClient) closeOnPanic(message string, err error) {
	c.panicked.Store(true)
	c.logger.Error(message, zap.String("conn", c.connID), zap.Error(publicerror.Log(err)), recovered.Stack(err))
	// Neither a write blocked on a client that stopped reading nor frames a
	// cork holds may keep the close frame back.
	_ = c.conn.UnderlyingConn().SetWriteDeadline(time.Now().Add(disconnectWait))
	if c.cork != nil {
		_ = c.cork.Uncork()
	}
	_ = c.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseInternalServerErr, panicCloseReason),
		time.Now().Add(disconnectWait))
	_ = c.conn.Close()
}

// writePump writes messages to the WebSocket connection
func (c *subscriptionClient) writePump() {
	var ticker *time.Ticker
	if c.enableKeepAlive {
		ticker = time.NewTicker(c.pingPeriod())
		c.logger.Debug("WebSocket keep-alive enabled",
			zap.Duration("ping_period", c.pingPeriod()),
			zap.Duration("pong_wait", c.pongWait))
	}

	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
		_ = c.conn.Close()
	}()

	if err := recovered.Call(func() error {
		c.writeMessages(ticker)
		return nil
	}); err != nil {
		c.closeOnPanic("writing to a connection panicked", err)
	}
}

// writeMessages writes what is due until the connection ends. ticker is nil
// without keep-alive.
func (c *subscriptionClient) writeMessages(ticker *time.Ticker) {
	var ready, failed <-chan struct{}
	if c.stream != nil {
		ready, failed = c.stream.Ready(), c.stream.Done()
	}
	// A write blocked on a client that stopped reading would hold a
	// connection being disconnected (by the engine, or by Close in direct
	// delivery) open until writeWait; bound it.
	disconnected := failed
	if c.stream == nil {
		disconnected = c.shutdown
	}
	go func() {
		select {
		case <-disconnected:
			_ = c.conn.UnderlyingConn().SetWriteDeadline(time.Now().Add(disconnectWait))
		case <-c.ctx.Done():
		}
	}()
	var ping <-chan time.Time // never sends without keep-alive
	if ticker != nil {
		ping = ticker.C
	}
	w := &frameWriter{}
	b := &batcher{}
	defer b.stopTimer()

	for {
		select {
		case <-ready:
			if !c.writeFrames(w, b, ping) {
				return
			}

		case <-failed:
			c.writeFrames(w, b, ping) // writes the reason and closes
			return

		case <-b.timer.expired:
			if !c.flush(w, b, writeWait) {
				return
			}

		case <-c.ctx.Done():
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
			return

		case <-c.shutdown:
			_ = c.conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"),
				time.Now().Add(disconnectWait))
			return

		case message := <-c.send:
			if !c.writeQueued(w, b, message) {
				return
			}

		case <-ping:
			if !c.ping() {
				return
			}
		}
	}
}

// ping sends a keep-alive ping.
func (c *subscriptionClient) ping() bool {
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
		c.logger.Debug("ping failed", zap.Error(err))
		return false
	}
	c.logger.Debug("sent ping message")
	return true
}

// frameWriter builds the "next" messages of engine frames, reusing one
// buffer; the frame's payload is copied in as encoded, once per event.
type frameWriter struct {
	buf []byte
	ids map[string][]byte // subscription id -> its JSON string
}

func (w *frameWriter) next(f stream.Frame) []byte {
	id, ok := w.ids[f.Sub]
	if !ok {
		id, _ = json.Marshal(f.Sub)
		if w.ids == nil {
			w.ids = make(map[string][]byte)
		}
		w.ids[f.Sub] = id
	}
	w.buf = append(w.buf[:0], `{"id":`...)
	w.buf = append(w.buf, id...)
	w.buf = append(w.buf, `,"type":"next","payload":`...)
	w.buf = append(w.buf, f.Payload...)
	w.buf = append(w.buf, '}')
	return w.buf
}

// writeFrames writes the frames the engine queued for the connection. It
// returns false when the connection must close: a write failed, or the
// engine disconnected it (the client is told why). A batching connection
// holds the "next" messages until its batch is due.
//
// Frames to be executed are written one by one, and what else is due is
// written between them, so nothing waits for more than one execution.
func (c *subscriptionClient) writeFrames(w *frameWriter, b *batcher, ping <-chan time.Time) bool {
	frames, err := c.stream.Take()
	if err != nil {
		// Held frames are older than what the disconnect left undelivered:
		// writing them first keeps resumeFrom true. A connection the client
		// ended is told nothing more.
		if c.ctx.Err() != nil || c.flush(w, b, disconnectWait) {
			c.writeDisconnect(err)
		}
		return false
	}
	if !c.startBatching(w, b) {
		return false
	}
	// The batch's frames go out in one write.
	executed := slices.ContainsFunc(frames, func(f stream.Frame) bool { return f.Shared != nil })
	corked := c.cork != nil && !executed
	if corked {
		c.cork.Cork()
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	ok := true
	for _, f := range frames {
		var data []byte
		if f.Shared != nil {
			if ok = c.writeDue(w, b, ping); !ok {
				break
			}
			out, sub := c.renderFrame(f)
			if out.failed {
				// Flushed first, as for an ended subscription.
				ok = c.flush(w, b, writeWait)
				data = c.failedMessage(sub)
			} else if f.Payload = out.data; f.Payload == nil {
				continue
			}
			if !ok {
				break
			}
		}
		switch {
		case f.Shared != nil && f.Payload == nil: // data says why
		case f.Err != nil:
			// Flushed first: endedMessage forgets the subscription, whose
			// held frames would be dropped as completed ones.
			ok = c.flush(w, b, writeWait)
			data = c.endedMessage(f)
		case b.on():
			ok = c.hold(w, b, f)
		default:
			data = w.next(f)
		}
		if !ok {
			break
		}
		if data == nil {
			continue
		}
		if executed {
			// Set here: the time an execution took is not the write's.
			_ = c.conn.SetWriteDeadline(time.Now().Add(c.server.executedFrameWait()))
		}
		if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
			ok = false
			break
		}
	}
	if corked && c.cork.Uncork() != nil {
		return false
	}
	return ok
}

func (s *SubscriptionServer) executedFrameWait() time.Duration {
	if s.frameWait > 0 {
		return s.frameWait
	}
	return writeWait
}

// writeDue writes the queued messages, the batch whose interval ended and a
// due ping, without waiting for any.
func (c *subscriptionClient) writeDue(w *frameWriter, b *batcher, ping <-chan time.Time) bool {
	for {
		select {
		case message := <-c.send:
			if !c.writeQueued(w, b, message) {
				return false
			}
		case <-b.timer.expired:
			if !c.flush(w, b, writeWait) {
				return false
			}
		case <-ping:
			if !c.ping() {
				return false
			}
		default:
			return true
		}
	}
}

// renderFrame renders a frame of a shared topic for its subscription, nothing
// once that ended.
func (c *subscriptionClient) renderFrame(f stream.Frame) (rendered, *clientSubscription) {
	shared, isShared := f.Shared.(*sharedEvent)
	sub, isSub := f.Tag.(*clientSubscription)
	if !isShared || !isSub || sub.plan == nil {
		return rendered{}, nil
	}
	return sub.plan.render(sub.ctx, c.values, &c.server.renders, shared), sub
}

// failedMessage ends a subscription whose message could not be made and
// returns the "error" message that says so, nil when it had ended.
func (c *subscriptionClient) failedMessage(sub *clientSubscription) []byte {
	c.mu.Lock()
	current := c.subscriptions[sub.id] == sub
	if current {
		delete(c.subscriptions, sub.id)
		sub.cancelFunc()
		if c.stream != nil {
			c.stream.Unsubscribe(sub.id)
		} else if c.server.eventBus != nil {
			c.server.eventBus.Unsubscribe(c.busID(sub.id))
		}
	}
	c.mu.Unlock()
	if !current {
		return nil
	}
	data, _ := json.Marshal(plainErrorMessage(sub.id, publicerror.Internal))
	return data
}

// endedMessage forgets the subscription the engine ended and returns the
// "error" message that tells the client why, nil when the client completed it
// meanwhile: the id may be that of another subscription since.
func (c *subscriptionClient) endedMessage(f stream.Frame) []byte {
	c.mu.Lock()
	sub, ok := c.subscriptions[f.Sub]
	current := ok && sub == f.Tag
	if current {
		delete(c.subscriptions, f.Sub)
		sub.cancelFunc()
	}
	c.mu.Unlock()
	if !current {
		return nil
	}
	c.logger.Warn("Ending a subscription", zap.String("conn", c.connID), zap.String("id", f.Sub), zap.Error(publicerror.Log(f.Err)))
	message, code, ext := resumeError(f.Err)
	msg := errorMessage(f.Sub, message, code, ext)
	if code == "" { // the outbox could not be read
		msg = plainErrorMessage(f.Sub, message)
	}
	data, _ := json.Marshal(msg)
	return data
}

// resumeError returns the message, extensions.code and further extensions of
// a failure to read the stored events of a resuming subscription; an empty
// code for any other error the engine ends a subscription with.
func resumeError(err error) (string, string, map[string]interface{}) {
	var (
		tooOld *stream.TooOldError
		busy   *stream.RetryLaterError
	)
	switch {
	case errors.As(err, &tooOld):
		ext := map[string]interface{}{}
		if tooOld.Oldest != 0 {
			ext["oldest"] = tooOld.Oldest
		}
		return fmt.Sprintf("events from sequence %d are no longer kept; start again from a snapshot (streamSequence)", tooOld.From),
			"SEQUENCE_TOO_OLD", ext
	case errors.As(err, &busy):
		return "the server is busy reading stored events; resume later", constants.GraphQLCodeRetryLater,
			map[string]interface{}{"retryAfterMs": busy.After.Milliseconds()}
	case errors.Is(err, stream.ErrDelivery):
		return publicerror.Internal, "", nil
	default:
		return "failed to create subscription", "", nil
	}
}

// disconnectWait bounds the writes that tell a disconnected client why.
const disconnectWait = time.Second

// writeDisconnect tells the client why the engine disconnected it. A slow
// connection gets an error per subscription with the change stream
// sequence to resubscribe from (extensions.resumeFrom), then a close frame.
func (c *subscriptionClient) writeDisconnect(err error) {
	var slow *stream.SlowError
	if !errors.As(err, &slow) {
		if c.ctx.Err() == nil { // the engine stopped with its event bus
			_ = c.conn.SetWriteDeadline(time.Now().Add(disconnectWait))
			_ = c.conn.WriteMessage(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseGoingAway, "event stream stopped"))
		}
		return
	}
	c.logger.Warn("Disconnecting slow subscriber", zap.String("conn", c.connID), zap.Uint64("resume_from", slow.ResumeFrom))
	message := "subscriber too slow"
	ext := map[string]interface{}{"code": "SLOW_SUBSCRIBER"}
	if slow.ResumeFrom != 0 {
		message = fmt.Sprintf("subscriber too slow; resubscribe from sequence %d", slow.ResumeFrom)
		ext["resumeFrom"] = slow.ResumeFrom
	}
	payload, _ := json.Marshal([]map[string]interface{}{{"message": message, "extensions": ext}})
	c.mu.RLock()
	ids := make([]string, 0, len(c.subscriptions))
	for id := range c.subscriptions {
		ids = append(ids, id)
	}
	c.mu.RUnlock()
	for _, id := range ids {
		data, _ := json.Marshal(wsMessage{ID: id, Type: "error", Payload: payload})
		_ = c.conn.SetWriteDeadline(time.Now().Add(disconnectWait))
		if c.conn.WriteMessage(websocket.TextMessage, data) != nil {
			return
		}
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(disconnectWait))
	_ = c.conn.WriteMessage(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "subscriber too slow"))
}

// handleMessage processes incoming WebSocket messages
func (c *subscriptionClient) handleMessage(data []byte) {
	var msg wsMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		c.logger.Error("failed to unmarshal message",
			zap.Error(err),
			zap.String("raw_message", string(data)),
		)
		return
	}

	c.logger.Info("handling WebSocket message",
		zap.String("type", msg.Type),
		zap.String("id", msg.ID),
	)

	switch msg.Type {
	case "connection_init":
		c.stopInitTimer()
		c.logger.Info("received connection_init")
		c.handleInit(msg.Payload)

	case "subscribe":
		c.logger.Info("received subscribe request", zap.String("id", msg.ID))
		c.handleSubscribe(msg.ID, msg.Payload)

	case "complete":
		c.logger.Info("received complete request", zap.String("id", msg.ID))
		c.handleComplete(msg.ID)

	case "ping":
		c.logger.Debug("received ping, sending pong")
		c.sendMessage(wsMessage{Type: "pong"})

	default:
		c.logger.Warn("unknown message type",
			zap.String("type", msg.Type),
			zap.String("raw_message", string(data)),
		)
	}
}

// handleSubscribe handles subscription requests
func (c *subscriptionClient) handleSubscribe(id string, payload json.RawMessage) {
	c.logger.Info("processing subscribe request",
		zap.String("id", id),
		zap.String("payload", string(payload)),
	)

	var sub subscribePayload
	if err := json.Unmarshal(payload, &sub); err != nil {
		c.logger.Error("failed to parse subscription payload",
			zap.String("id", id),
			zap.Error(err),
		)
		c.sendError(id, "invalid payload")
		return
	}

	request, ok := c.readSubscription(id, sub)
	if !ok {
		return
	}
	subType, variables := request.kind, request.variables

	if limit := c.server.maxSubscriptions; limit > 0 && c.atLimit(id, limit) {
		c.sendErrorCode(id, fmt.Sprintf("too many subscriptions on this connection (limit %d)", limit),
			"TOO_MANY_SUBSCRIPTIONS", map[string]interface{}{"limit": limit})
		return
	}

	if request.plan != nil && c.atFormatLimit(id) {
		c.sendErrorCode(id, fmt.Sprintf("too many subscriptions with payloadFormat on this connection (limit %d)", maxFormatSubscriptions),
			"TOO_MANY_SUBSCRIPTIONS", map[string]interface{}{"limit": maxFormatSubscriptions})
		return
	}

	// Subscribe to EventBus
	if c.server.eventBus == nil {
		c.logger.Error("EventBus not available",
			zap.String("id", id),
			zap.String("type", subType),
		)
		c.sendError(id, "event bus not available")
		return
	}

	var (
		eventType events.EventType
		filter    *events.Filter
		err       error
	)
	switch subType {
	case "newBlock":
		eventType = events.EventTypeBlock
	case "newTransaction":
		eventType = events.EventTypeTransaction
		filter, err = buildTransactionFilter(variables["filter"])
		if err != nil {
			c.sendFailure(id, err)
			return
		}
	case "newPendingTransactions":
		eventType = events.EventTypeTransaction
	case "logs":
		eventType = events.EventTypeLog
		filter, err = buildLogFilter(variables["filter"])
		if err != nil {
			c.sendFailure(id, err)
			return
		}
	case "chainConfig":
		eventType = events.EventTypeChainConfig
	case "validatorSet":
		eventType = events.EventTypeValidatorSet
	case "reorg":
		eventType = events.EventTypeReorg
	default:
		spec, ok := registeredSubscription(subType)
		if !ok {
			c.sendError(id, "unknown subscription type")
			return
		}
		eventType = spec.EventType
		if spec.Filter != nil {
			filter, err = spec.Filter(variables)
			if err != nil {
				c.sendFailure(id, err)
				return
			}
		}
	}

	// Parse replayLast parameter
	replayLast := parseReplayLast(variables["replayLast"])

	// fromSequence resumes from a change stream sequence (R3-4): the
	// events from there that are kept, then live ones.
	var from uint64
	resume := variables["fromSequence"] != nil
	if resume {
		if from, err = parseUint64Value(variables["fromSequence"]); err != nil {
			c.sendError(id, "invalid fromSequence")
			return
		}
		if c.stream == nil {
			c.sendErrorCode(id, "fromSequence needs the subscription engine (api.subscription_engine)", "RESUME_UNSUPPORTED", nil)
			return
		}
	}

	if c.stream != nil {
		// The connection's lock is held until the engine has the
		// subscription (which never waits), so that a disconnect tells the
		// client to resume it only when the engine counted its position, and
		// endedMessage finds it however early its reading fails.
		subCtx, subCancel := context.WithCancel(c.ctx)
		clientSub := &clientSubscription{id: id, subType: subType, cancelFunc: subCancel, plan: request.plan, ctx: subCtx}
		topicName := subType
		if request.plan != nil {
			topicName = graphqlTopic + subType
		}
		sel := subscriptionSelector(eventType, filter)
		sel.Tag = clientSub
		added, err := c.addSubscription(clientSub, func() error {
			if resume {
				return c.stream.SubscribeFrom(c.ctx, id, topicName, sel, from)
			}
			return c.stream.Subscribe(id, topicName, sel, replayLast)
		})
		if !added {
			c.sendError(id, fmt.Sprintf("subscriber for %s already exists", id))
			return
		}
		if err != nil {
			if errors.Is(err, stream.ErrNoOutbox) {
				c.sendErrorCode(id, "resuming from a sequence is not supported: events are not kept (eventbus.outbox)", "RESUME_UNSUPPORTED", nil)
			} else {
				c.logger.Error("failed to create subscription", zap.String("id", id), zap.Error(publicerror.Log(err)))
				c.sendError(id, "failed to create subscription")
			}
			return
		}
		c.logger.Info("subscription started", zap.String("id", id), zap.String("type", subType))
		return
	}

	// Create subscription ID
	subID := c.busID(id)
	opts := events.SubscribeOptions{
		ReplayLast: replayLast, // channel size: the bus default (eventbus.subscriber_buffer_size)
	}
	eventSub := c.server.eventBus.SubscribeWithOptions(subID, []events.EventType{eventType}, filter, opts)
	if eventSub == nil {
		c.sendError(id, "failed to create subscription")
		return
	}

	if replayLast > 0 {
		c.logger.Info("subscription with replay",
			zap.String("id", id),
			zap.String("type", subType),
			zap.Int("replayLast", replayLast),
		)
	}

	// Create context for this subscription
	subCtx, subCancel := context.WithCancel(c.ctx)

	// Store subscription
	clientSub := &clientSubscription{
		id:         id,
		subType:    subType,
		eventSub:   eventSub,
		cancelFunc: subCancel,
		replaced:   make(chan struct{}),
		plan:       request.plan,
		ctx:        subCtx,
	}

	c.mu.Lock()
	// A repeated id replaces the subscription (the bus did above, and sends
	// nothing more to the old one): its event loop ends once it has sent what
	// is queued.
	if old, ok := c.subscriptions[id]; ok {
		close(old.replaced)
	}
	c.subscriptions[id] = clientSub
	c.mu.Unlock()

	// Start goroutine to handle events
	go c.eventLoop(subCtx, clientSub)

	c.logger.Info("subscription started",
		zap.String("id", id),
		zap.String("type", subType),
	)
}

// addSubscription records sub and runs subscribe under the connection's lock;
// added is false when the id is in use. A replay filters and encodes events
// inside subscribe, so the lock is released by defer: the cleanup of a
// connection that panicked takes it.
func (c *subscriptionClient) addSubscription(sub *clientSubscription, subscribe func() error) (added bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.subscriptions[sub.id]; dup {
		return false, nil
	}
	c.subscriptions[sub.id] = sub
	if err = subscribe(); err != nil {
		delete(c.subscriptions, sub.id)
	}
	return true, err
}

// atLimit reports whether the connection runs limit subscriptions and id
// would be another one.
func (c *subscriptionClient) atLimit(id string, limit int) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, running := c.subscriptions[id]
	return !running && len(c.subscriptions) >= limit
}

// atFormatLimit reports whether the connection runs as many subscriptions
// with a document to execute as it may and id would be another one.
func (c *subscriptionClient) atFormatLimit(id string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	n := 0
	for other, sub := range c.subscriptions {
		if sub.plan != nil && other != id {
			n++
		}
	}
	return n >= maxFormatSubscriptions
}

// eventLoop handles events for a subscription. A panic while handling one
// closes the connection.
func (c *subscriptionClient) eventLoop(ctx context.Context, sub *clientSubscription) {
	defer sub.cancelFunc()
	if err := recovered.Call(func() error {
		c.handleEvents(ctx, sub)
		return nil
	}); err != nil {
		c.closeOnPanic("handling an event panicked", err)
	}
}

// handleEvents handles a subscription's events until it ends.
func (c *subscriptionClient) handleEvents(ctx context.Context, sub *clientSubscription) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-sub.eventSub.Channel:
			if !ok {
				return
			}
			c.handleEvent(sub, event)
		case <-sub.replaced:
			for {
				select {
				case <-ctx.Done():
					return
				case event, ok := <-sub.eventSub.Channel:
					if !ok {
						return
					}
					c.handleEvent(sub, event)
				default:
					return
				}
			}
		}
	}
}

// handleComplete handles subscription completion
func (c *subscriptionClient) handleComplete(id string) {
	c.mu.Lock()
	if sub, ok := c.subscriptions[id]; ok {
		// Cancel the event loop
		sub.cancelFunc()
		// Unsubscribe from the engine or the EventBus
		if c.stream != nil {
			c.stream.Unsubscribe(id)
		} else if c.server.eventBus != nil {
			c.server.eventBus.Unsubscribe(c.busID(id))
		}
		delete(c.subscriptions, id)
	}
	c.mu.Unlock()

	c.logger.Info("subscription completed", zap.String("id", id))
}

// handleEvent sends an event of a direct (bus) subscription.
func (c *subscriptionClient) handleEvent(sub *clientSubscription, event interface{}) {
	c.logger.Debug("handling event",
		zap.String("id", sub.id),
		zap.String("type", sub.subType),
	)
	ev, ok := event.(events.Event)
	if !ok {
		return
	}
	var data []byte
	if sub.plan == nil {
		data, ok = subscriptionEncoder(sub.subType)(ev)
	} else if shared, accepted := newSharedEvent(sub.subType, ev); accepted {
		out := sub.plan.render(sub.ctx, c.values, &c.server.renders, shared)
		if out.failed {
			if message := c.failedMessage(sub); message != nil {
				c.enqueue(message)
			}
			return
		}
		data, ok = out.data, out.data != nil
	}
	if ok {
		c.sendMessage(wsMessage{ID: sub.id, Type: "next", Payload: data})
	}
}

// subscriptionValue returns the value of subscription field subType for an
// event; false skips the event.
func subscriptionValue(subType string, event events.Event) (interface{}, bool) {
	var payload interface{}

	switch subType {
	case "newBlock":
		if blockEvent, ok := event.(*events.BlockEvent); ok {
			blockData := map[string]interface{}{
				"number":           blockEvent.Number,
				"hash":             blockEvent.Hash.Hex(),
				"timestamp":        blockEvent.CreatedAt.Unix(),
				"transactionCount": blockEvent.TxCount,
			}
			// Add parentHash and miner if block is available
			if blockEvent.Block != nil {
				blockData["parentHash"] = blockEvent.Block.ParentHash().Hex()
				blockData["miner"] = blockEvent.Block.Coinbase().Hex()
			}
			payload = blockData
		}

	case "newTransaction":
		if txEvent, ok := event.(*events.TransactionEvent); ok {
			txData := map[string]interface{}{
				"hash":        txEvent.Hash.Hex(),
				"from":        txEvent.From.Hex(),
				"value":       txEvent.Value,
				"blockNumber": txEvent.BlockNumber,
			}
			// Add to address if available
			if txEvent.To != nil {
				txData["to"] = txEvent.To.Hex()
			}
			payload = txData
		}

	case "newPendingTransactions":
		if txEvent, ok := event.(*events.TransactionEvent); ok {
			pendingData := map[string]interface{}{
				"hash":  txEvent.Hash.Hex(),
				"from":  txEvent.From.Hex(),
				"value": txEvent.Value,
			}
			if txEvent.To != nil {
				pendingData["to"] = txEvent.To.Hex()
			}
			if tx := txEvent.Transaction(); tx != nil {
				pendingData["nonce"] = tx.Nonce()
				pendingData["gas"] = tx.Gas()
				pendingData["type"] = fmt.Sprintf("0x%x", tx.Type())
				if gasPrice := tx.GasPrice(); gasPrice != nil {
					pendingData["gasPrice"] = gasPrice.String()
				}
				if maxFee := tx.GasFeeCap(); maxFee != nil {
					pendingData["maxFeePerGas"] = maxFee.String()
				}
				if maxPriority := tx.GasTipCap(); maxPriority != nil {
					pendingData["maxPriorityFeePerGas"] = maxPriority.String()
				}
			} else {
				pendingData["type"] = "0x0"
			}
			payload = pendingData
		}

	case "logs":
		if logEvent, ok := event.(*events.LogEvent); ok && logEvent.Log != nil {
			topicStrings := make([]string, len(logEvent.Log.Topics))
			for i, topic := range logEvent.Log.Topics {
				topicStrings[i] = topic.Hex()
			}
			logData := map[string]interface{}{
				"address":          logEvent.Log.Address.Hex(),
				"topics":           topicStrings,
				"data":             hexutil.Encode(logEvent.Log.Data),
				"blockNumber":      logEvent.Log.BlockNumber,
				"transactionHash":  logEvent.Log.TxHash.Hex(),
				"transactionIndex": logEvent.Log.TxIndex,
				"logIndex":         logEvent.Log.Index,
				"removed":          logEvent.Log.Removed,
			}
			if (logEvent.Log.BlockHash != common.Hash{}) {
				logData["blockHash"] = logEvent.Log.BlockHash.Hex()
			}
			payload = logData
		}

	case "chainConfig":
		if configEvent, ok := event.(*events.ChainConfigEvent); ok {
			configData := map[string]interface{}{
				"blockNumber": configEvent.BlockNumber,
				"blockHash":   configEvent.BlockHash.Hex(),
				"parameter":   configEvent.Parameter,
				"oldValue":    configEvent.OldValue,
				"newValue":    configEvent.NewValue,
			}
			payload = configData
		}

	case "validatorSet":
		if validatorEvent, ok := event.(*events.ValidatorSetEvent); ok {
			validatorData := map[string]interface{}{
				"blockNumber":      validatorEvent.BlockNumber,
				"blockHash":        validatorEvent.BlockHash.Hex(),
				"changeType":       validatorEvent.ChangeType,
				"validator":        validatorEvent.Validator.Hex(),
				"validatorSetSize": validatorEvent.ValidatorSetSize,
			}
			if validatorEvent.ValidatorInfo != "" {
				validatorData["validatorInfo"] = validatorEvent.ValidatorInfo
			}
			payload = validatorData
		}

	case "reorg":
		if reorgEvent, ok := event.(*events.ReorgEvent); ok {
			payload = reorgEventToMap(reorgEvent)
		}

	}

	if payload == nil {
		if spec, ok := registeredSubscription(subType); ok && spec.Payload != nil {
			return spec.Payload(event)
		}
	}
	return payload, payload != nil
}

func buildTransactionFilter(raw interface{}) (*events.Filter, error) {
	if raw == nil {
		return nil, nil
	}
	filterMap, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("invalid transaction filter format")
	}

	filter := events.NewFilter()

	// Parse from addresses
	if fromVal, ok := filterMap["from"]; ok {
		addresses, err := parseAddressList(fromVal)
		if err != nil {
			return nil, fmt.Errorf("invalid from address: %w", err)
		}
		filter.FromAddresses = addresses
	}

	// Parse to addresses
	if toVal, ok := filterMap["to"]; ok {
		addresses, err := parseAddressList(toVal)
		if err != nil {
			return nil, fmt.Errorf("invalid to address: %w", err)
		}
		filter.ToAddresses = addresses
	}

	// Parse block range
	if fromBlockVal, ok := filterMap["fromBlock"]; ok {
		blockNum, err := parseUint64Value(fromBlockVal)
		if err != nil {
			return nil, fmt.Errorf("invalid fromBlock: %w", err)
		}
		filter.FromBlock = blockNum
	}
	if toBlockVal, ok := filterMap["toBlock"]; ok {
		blockNum, err := parseUint64Value(toBlockVal)
		if err != nil {
			return nil, fmt.Errorf("invalid toBlock: %w", err)
		}
		filter.ToBlock = blockNum
	}

	if filter.IsEmpty() {
		return nil, nil
	}

	if err := filter.Validate(); err != nil {
		return nil, err
	}

	return filter, nil
}

func buildLogFilter(raw interface{}) (*events.Filter, error) {
	if raw == nil {
		return nil, nil
	}
	filterMap, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("invalid log filter format")
	}

	filter := events.NewFilter()

	if addrVal, ok := filterMap["address"]; ok {
		addrStr, ok := addrVal.(string)
		if !ok {
			return nil, fmt.Errorf("address must be a string")
		}
		address, err := parseAddress(addrStr)
		if err != nil {
			return nil, err
		}
		filter.Addresses = append(filter.Addresses, address)
	}

	if addrsVal, ok := filterMap["addresses"]; ok {
		addresses, err := parseAddressList(addrsVal)
		if err != nil {
			return nil, err
		}
		filter.Addresses = append(filter.Addresses, addresses...)
	}

	if topicsVal, ok := filterMap["topics"]; ok {
		topicsSlice, ok := topicsVal.([]interface{})
		if !ok {
			return nil, fmt.Errorf("topics must be an array")
		}
		for _, entry := range topicsSlice {
			topicSet, err := parseTopicEntry(entry)
			if err != nil {
				return nil, err
			}
			filter.Topics = append(filter.Topics, topicSet)
		}
	}

	if fromVal, ok := filterMap["fromBlock"]; ok {
		blockNum, err := parseUint64Value(fromVal)
		if err != nil {
			return nil, fmt.Errorf("invalid fromBlock: %w", err)
		}
		filter.FromBlock = blockNum
	}
	if toVal, ok := filterMap["toBlock"]; ok {
		blockNum, err := parseUint64Value(toVal)
		if err != nil {
			return nil, fmt.Errorf("invalid toBlock: %w", err)
		}
		filter.ToBlock = blockNum
	}

	if filter.IsEmpty() {
		return nil, nil
	}

	if err := filter.Validate(); err != nil {
		return nil, err
	}

	return filter, nil
}

func parseAddressList(value interface{}) ([]common.Address, error) {
	switch v := value.(type) {
	case []interface{}:
		addresses := make([]common.Address, 0, len(v))
		for _, item := range v {
			addrStr, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("address must be a string")
			}
			addr, err := parseAddress(addrStr)
			if err != nil {
				return nil, err
			}
			addresses = append(addresses, addr)
		}
		return addresses, nil
	case string:
		addr, err := parseAddress(v)
		if err != nil {
			return nil, err
		}
		return []common.Address{addr}, nil
	default:
		return nil, fmt.Errorf("addresses must be an array or string")
	}
}

func parseAddress(value string) (common.Address, error) {
	if !common.IsHexAddress(value) {
		return common.Address{}, fmt.Errorf("invalid address: %s", value)
	}
	return common.HexToAddress(value), nil
}

// parseReplayLast parses the replayLast parameter from subscription variables
// Returns 0 if not specified or invalid, capped at 100 maximum
func parseReplayLast(value interface{}) int {
	if value == nil {
		return 0
	}

	var replayLast int

	switch v := value.(type) {
	case float64:
		// JSON numbers are decoded as float64
		replayLast = int(v)
	case int:
		replayLast = v
	case int64:
		replayLast = int(v)
	default:
		return 0
	}

	// Validate range: must be positive and capped at 100
	if replayLast < 0 {
		return 0
	}
	if replayLast > 100 {
		return 100
	}

	return replayLast
}

func parseTopicEntry(entry interface{}) ([]common.Hash, error) {
	switch v := entry.(type) {
	case nil:
		return nil, nil
	case string:
		if v == "" {
			return nil, nil
		}
		hash, err := parseHashString(v)
		if err != nil {
			return nil, err
		}
		return []common.Hash{hash}, nil
	case []interface{}:
		if len(v) == 0 {
			return nil, nil
		}
		hashes := make([]common.Hash, 0, len(v))
		for _, item := range v {
			if item == nil {
				return nil, nil
			}
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("topic entry must be a string")
			}
			hash, err := parseHashString(str)
			if err != nil {
				return nil, err
			}
			hashes = append(hashes, hash)
		}
		return hashes, nil
	default:
		return nil, fmt.Errorf("invalid topic entry type")
	}
}

func parseHashString(value string) (common.Hash, error) {
	if !strings.HasPrefix(value, "0x") {
		return common.Hash{}, fmt.Errorf("hash must be hex string")
	}
	if len(value) != 66 {
		return common.Hash{}, fmt.Errorf("hash must be 32 bytes: %s", value)
	}
	return common.HexToHash(value), nil
}

func parseUint64Value(value interface{}) (uint64, error) {
	switch v := value.(type) {
	case float64:
		return uint64(v), nil
	case int:
		return uint64(v), nil
	case int64:
		return uint64(v), nil
	case string:
		if strings.HasPrefix(v, "0x") || strings.HasPrefix(v, "0X") {
			parsed, err := strconv.ParseUint(v[2:], 16, 64)
			if err != nil {
				return 0, err
			}
			return parsed, nil
		}
		parsed, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return 0, err
		}
		return parsed, nil
	default:
		return 0, fmt.Errorf("unsupported number type %T", value)
	}
}

// sendMessage sends a message to the client
func (c *subscriptionClient) sendMessage(msg wsMessage) {
	data, err := json.Marshal(msg)
	if err != nil {
		c.logger.Error("failed to marshal message", zap.Error(err))
		return
	}

	c.logger.Debug("sending WebSocket message",
		zap.String("type", msg.Type),
		zap.String("id", msg.ID),
		zap.String("message", string(data)),
	)

	if !c.enqueue(data) {
		c.logger.Warn("send buffer full, dropping message",
			zap.String("type", msg.Type),
		)
	}
}

// enqueue queues a message for writePump without waiting; false when the
// queue is full. The message of a closing connection is dropped silently.
func (c *subscriptionClient) enqueue(data []byte) bool {
	select {
	case <-c.ctx.Done():
		return true // the send channel is never closed
	case c.send <- data:
		return true
	default:
		return false
	}
}

// sendError sends an error message
func (c *subscriptionClient) sendError(id string, errMsg string) {
	c.logger.Error("sending error to client",
		zap.String("id", id),
		zap.String("error", errMsg),
	)
	c.sendMessage(plainErrorMessage(id, errMsg))
}

// plainErrorMessage is the "error" message of subscription id without a code.
func plainErrorMessage(id, errMsg string) wsMessage {
	payload, _ := json.Marshal([]map[string]string{
		{"message": errMsg},
	})
	return wsMessage{ID: id, Type: "error", Payload: payload}
}

// sendFailure sends what the client may read of err.
func (c *subscriptionClient) sendFailure(id string, err error) {
	if !publicerror.Allowed(err) {
		c.logger.Error("subscription failed", zap.String("id", id), zap.Error(publicerror.Log(err)))
	}
	c.sendError(id, publicerror.Text(err))
}

// sendErrorCode sends an error message with extensions.code (and further
// extensions).
func (c *subscriptionClient) sendErrorCode(id, errMsg, code string, ext map[string]interface{}) {
	c.sendMessage(errorMessage(id, errMsg, code, ext))
}

// errorMessage is the "error" message of subscription id with
// extensions.code (and further extensions).
func errorMessage(id, errMsg, code string, ext map[string]interface{}) wsMessage {
	if ext == nil {
		ext = map[string]interface{}{}
	}
	ext["code"] = code
	payload, _ := json.Marshal([]map[string]interface{}{{"message": errMsg, "extensions": ext}})
	return wsMessage{ID: id, Type: "error", Payload: payload}
}

// cleanup unsubscribes from all EventBus subscriptions
func (c *subscriptionClient) cleanup() {
	// Cancel main context to stop all event loops
	c.cancel()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.logger.Info("cleaning up WebSocket client", zap.Int("subscriptions", len(c.subscriptions)))

	if c.stream != nil {
		c.stream.Close()
	}

	// Unsubscribe all subscriptions from EventBus
	if c.stream == nil && c.server.eventBus != nil {
		for id, sub := range c.subscriptions {
			c.logger.Debug("unsubscribing",
				zap.String("id", id),
				zap.String("type", sub.subType),
			)
			sub.cancelFunc()
			c.server.eventBus.Unsubscribe(c.busID(id))
		}
	}

	// c.send is not closed: event loops may still be sending. writePump
	// stops on c.ctx, which was cancelled above.
	c.subscriptions = make(map[string]*clientSubscription)
	c.logger.Info("WebSocket client cleanup completed")
}

// SetEventBus sets the EventBus (for dependency injection)
func (s *SubscriptionServer) SetEventBus(bus *events.EventBus) {
	s.engineMu.Lock()
	s.eventBus = bus
	s.engineMu.Unlock()
	s.subscriptionEngine()
}

// SubscriptionHandler returns a handler that checks for EventBus availability
func (s *SubscriptionServer) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isClosed() {
			http.Error(w, "subscriptions are shutting down", http.StatusServiceUnavailable)
			return
		}
		if s.eventBus == nil {
			s.logger.Error("EventBus not available for WebSocket subscriptions",
				zap.String("remote_addr", r.RemoteAddr),
			)
			http.Error(w, "subscriptions not available", http.StatusServiceUnavailable)
			return
		}
		s.logger.Debug("EventBus available, proceeding with WebSocket upgrade")
		s.ServeHTTP(w, r)
	}
}

// SubscriptionContext holds context for subscription operations
type SubscriptionContext struct {
	context.Context
	EventBus *events.EventBus
}
