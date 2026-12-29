package stream

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/bits"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/recovered"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// The subscription engine (refactoring plan R3-3) delivers events to many
// client connections (GraphQL subscriptions) without letting one slow
// client hold up the others:
//
//   - Subscriptions are indexed by event type and, when they name keys, by
//     key, so publishing tries only those that can match (index.go).
//   - Each topic (a subscription kind, such as newBlock) encodes an event
//     once; every connection that receives it shares the bytes.
//   - Each connection has a bounded queue that its writer goroutine drains.
//     Publishing never waits for a connection. A connection whose queue is
//     full is disconnected with the sequence to resubscribe from
//     (SlowError), instead of silently losing events.

// Defaults of EngineConfig.
const (
	DefaultEngineBuffer  = 16384
	DefaultEngineHistory = 100
)

// EngineConfig configures an Engine.
type EngineConfig struct {
	// Buffer is how many frames a connection may have queued. A connection
	// that falls further behind is disconnected.
	Buffer int
	// History is how many recent events are kept for subscriptions that
	// ask for a replay.
	History int
	// MaxCatchUpReads is how many outbox reads resuming subscriptions run at
	// a time (0: DefaultMaxCatchUpReads).
	MaxCatchUpReads int
	// ReadWait is how long a resuming subscription waits for one read, its
	// turn included, before it fails with *RetryLaterError (0:
	// DefaultReadWait).
	ReadWait time.Duration
	// Logger logs what the engine's own goroutines cannot return to a
	// caller (nil: nothing is logged).
	Logger *zap.Logger
}

// Encoder encodes an event for a topic; false skips the event.
type Encoder func(events.Event) ([]byte, bool)

// SharedEncoder makes the value of an event that the writers of a shared
// topic's connections finish themselves; false skips the event. It runs
// while publishing, so it must not wait: what takes long belongs to the
// value and is done by its readers.
type SharedEncoder func(events.Event) (any, bool)

// Frame is one encoded event for one subscription of a connection.
// Payload is shared between connections and must not be modified.
//
// A frame with Err ends its subscription and carries no event. Tag is the
// Selector's Tag of the frame's subscription (set on the frames Take
// returns), so a writer that holds frames can tell a subscription from a
// later one of the same id.
//
// A frame of a shared topic has Shared instead of Payload: the value its
// SharedEncoder made, one per published event for all connections.
type Frame struct {
	Sub     string
	Seq     uint64
	Payload []byte
	Shared  any
	Err     error
	Tag     any

	// sub is the subscription the frame was queued for: an id that was
	// completed and used again must not receive it.
	sub *subscription
}

// SlowError is the error of a connection disconnected because its queue
// was full. ResumeFrom is the lowest change stream sequence the disconnect
// left undelivered, over all of its subscriptions (0 if the events were not
// sequenced): resubscribing from it misses nothing and may repeat events.
type SlowError struct {
	ResumeFrom uint64
}

func (e *SlowError) Error() string {
	if e.ResumeFrom == 0 {
		return "stream: subscriber too slow"
	}
	return fmt.Sprintf("stream: subscriber too slow; resume from sequence %d", e.ResumeFrom)
}

// Errors of Conn.
var (
	ErrConnClosed   = errors.New("stream: connection closed")
	ErrUnknownTopic = errors.New("stream: unknown topic")
	ErrDuplicateSub = errors.New("stream: subscription id in use")
	// ErrDelivery ends a subscription a live event could not be delivered to.
	ErrDelivery = errors.New("stream: delivering an event failed")
)

type topic struct {
	eventType events.EventType
	encode    Encoder
	share     SharedEncoder // set instead of encode for a shared topic
}

// frame returns the frame content of an event: false skips it.
func (t topic) frame(ev events.Event) (Frame, bool) {
	var f Frame
	var ok bool
	switch {
	case t.share != nil:
		f.Shared, ok = t.share(ev)
	case t.encode != nil:
		f.Payload, ok = t.encode(ev)
	}
	f.Seq = events.SequenceOf(ev)
	return f, ok
}

// tryFrame is frame with a panic as an error.
func (t topic) tryFrame(ev events.Event) (f Frame, ok bool, err error) {
	defer recovered.To(&err)
	f, ok = t.frame(ev)
	return f, ok, nil
}

// subscription is one subscription of a connection. keys, order and index
// are guarded by Engine.mu (keys and order do not change once registered);
// the fields below them by conn.mu.
type subscription struct {
	conn  *Conn
	id    string
	topic string
	match func(events.Event) bool

	keys  []Key
	order uint64     // of registration, which is the order of delivery
	index *typeIndex // nil while not registered

	// next is the lowest sequence still to deliver: sequenced events below
	// it were delivered already (a subscription that resumed from the
	// outbox, resume.go). 0 delivers every event.
	next uint64
	// cancel ends the reading of the outbox; nil for a live subscription.
	// It and tag do not change once the subscription is in conn.subs.
	cancel context.CancelFunc
	tag    any
	// failed is set when the subscription ended by itself and its Err frame
	// waits in the queue.
	failed bool
	// dropped is the highest sequence of the pending events that were dropped
	// for want of room: until next passes it, they are only in the outbox.
	dropped uint64
	// catching is true while the subscription reads the outbox; live
	// events wait in pending meanwhile.
	catching bool
	pending  []Frame
}

// selects reports whether s receives ev, with a panic of its filter as an
// error.
func (s *subscription) selects(ev events.Event) (selected bool, err error) {
	if s.match == nil {
		return true, nil
	}
	defer recovered.To(&err)
	return s.match(ev), nil
}

// Engine fans events out to connections.
type Engine struct {
	cfg EngineConfig

	// mu guards topics and changes of the index.
	mu        sync.Mutex
	topics    map[string]topic
	index     atomic.Pointer[map[events.EventType]*typeIndex]
	lastOrder uint64
	// subscriptions counts the registered subscriptions, each once.
	subscriptions atomic.Int64

	// outbox is where subscriptions resume from (SetOutbox). readSlots holds
	// one value per outbox read running.
	outbox    atomic.Pointer[outboxSource]
	readSlots atomic.Pointer[chan struct{}]
	readWait  time.Duration

	// pubMu serializes publishing with subscriptions that replay history.
	pubMu   sync.Mutex
	history []events.Event // ring of the last cfg.History events
	histAt  int
	lastSeq uint64
	closed  atomic.Bool

	conns sync.Map // *Conn -> struct{}

	published   atomic.Uint64
	frames      atomic.Uint64
	disconnects atomic.Uint64
}

// NewEngine returns an engine without topics.
func NewEngine(cfg EngineConfig) *Engine {
	if cfg.Buffer <= 0 {
		cfg.Buffer = DefaultEngineBuffer
	}
	if cfg.History <= 0 {
		cfg.History = DefaultEngineHistory
	}
	if cfg.ReadWait <= 0 {
		cfg.ReadWait = DefaultReadWait
	}
	if cfg.Logger == nil {
		cfg.Logger = zap.NewNop()
	}
	e := &Engine{cfg: cfg, readWait: cfg.ReadWait, topics: make(map[string]topic), history: make([]events.Event, cfg.History)}
	empty := make(map[events.EventType]*typeIndex)
	e.index.Store(&empty)
	e.SetMaxCatchUpReads(cfg.MaxCatchUpReads)
	return e
}

// AddTopic adds a topic: subscriptions to it receive the events of
// eventType that encode returns true for.
func (e *Engine) AddTopic(name string, eventType events.EventType, encode Encoder) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.topics[name] = topic{eventType: eventType, encode: encode}
}

// AddSharedTopic adds a topic whose frames carry a value made once per
// published event, for what differs between subscriptions and takes too long
// to make while publishing. Frames replayed or read from the outbox have a
// value of their own.
func (e *Engine) AddSharedTopic(name string, eventType events.EventType, share SharedEncoder) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.topics[name] = topic{eventType: eventType, share: share}
}

// EventTypes returns the event types of the topics.
func (e *Engine) EventTypes() []events.EventType {
	e.mu.Lock()
	defer e.mu.Unlock()
	seen := make(map[events.EventType]bool)
	var out []events.EventType
	for _, t := range e.topics {
		if !seen[t.eventType] {
			seen[t.eventType] = true
			out = append(out, t.eventType)
		}
	}
	return out
}

// Publish delivers an event to the subscriptions of its type. It never
// waits for a connection. Events must be published from one goroutine at a
// time, in stream order.
//
// A panic in what belongs to a subscription or a topic ends the subscriptions
// it concerns (ErrDelivery): the filter's own, or for an encoder every one of
// the topic that selects the event. Those functions only read the event and
// run without a lock on what they could leave half changed. A panic of the
// engine itself is not recovered.
func (e *Engine) Publish(ev events.Event) {
	e.pubMu.Lock()
	defer e.pubMu.Unlock()
	if e.closed.Load() {
		return
	}
	e.published.Add(1)
	seq := events.SequenceOf(ev)
	if seq != 0 {
		if e.lastSeq != 0 && seq > e.lastSeq+1 {
			// Events were lost before the engine (a full bus buffer): every
			// connection may have missed some, so all resubscribe from the
			// first missing one.
			e.failAll(&SlowError{ResumeFrom: e.lastSeq + 1})
		}
		if seq > e.lastSeq {
			e.lastSeq = seq
		}
	}
	e.history[e.histAt] = ev
	e.histAt = (e.histAt + 1) % len(e.history)

	x := (*e.index.Load())[ev.Type()]
	if x == nil {
		return
	}
	subs, err := x.candidates(ev)
	if err != nil {
		// Every subscription of the type is tried instead. The function stays
		// in use, so only the 1st, 2nd, 4th, 8th... panic is logged.
		x.keyPanics++
		if bits.OnesCount64(x.keyPanics) == 1 {
			e.logPanic("event key function panicked", err, zap.String("type", string(ev.Type())), zap.Uint64("panics", x.keyPanics))
		}
	}
	if len(subs) == 0 {
		return
	}
	enc := encodings{engine: e, ev: ev}
	var filterPanic error // the first one
	filterPanics := 0
	for _, s := range subs {
		selected, err := s.selects(ev)
		if err != nil {
			if filterPanics++; filterPanics == 1 {
				filterPanic = err
			}
			s.conn.failLive(s, seq)
			continue
		}
		if !selected {
			continue
		}
		f, ok, err := enc.get(s.topic)
		if err != nil { // the event is lost to s: it is told, not skipped
			s.conn.failLive(s, seq)
			continue
		}
		if !ok {
			continue
		}
		f.Sub = s.id
		if s.conn.deliver(s, f) {
			e.frames.Add(1)
		}
	}
	if filterPanic != nil { // once per event, however many subscriptions
		e.logPanic("subscription filter panicked", filterPanic, zap.String("type", string(ev.Type())), zap.Int("subscriptions", filterPanics))
	}
}

// encodings encodes one event once per topic, on first use.
type encodings struct {
	engine *Engine
	ev     events.Event
	done   []encoded
}

type encoded struct {
	topic string
	frame Frame
	ok    bool
	err   error // the encoder panicked
}

// get returns the frame of a topic; false skips the event. A panic of the
// encoder is logged once and is the error of each call for the topic.
func (c *encodings) get(name string) (Frame, bool, error) {
	for _, d := range c.done {
		if d.topic == name {
			return d.frame, d.ok, d.err
		}
	}
	e := c.engine
	e.mu.Lock()
	t := e.topics[name]
	e.mu.Unlock()
	f, ok, err := t.tryFrame(c.ev)
	if err != nil {
		e.logPanic("event encoder panicked", err, zap.String("topic", name))
	}
	c.done = append(c.done, encoded{topic: name, frame: f, ok: ok, err: err})
	return f, ok, err
}

// Close disconnects every connection with ErrConnClosed; later publishes
// are ignored.
func (e *Engine) Close() {
	e.pubMu.Lock()
	defer e.pubMu.Unlock()
	e.closed.Store(true)
	e.failAll(ErrConnClosed)
}

// Closed reports whether the engine was closed.
func (e *Engine) Closed() bool { return e.closed.Load() }

// failAll disconnects every connection with err.
func (e *Engine) failAll(err error) {
	e.conns.Range(func(k, _ any) bool {
		k.(*Conn).fail(err)
		return true
	})
}

// EngineStats are an engine's counters.
type EngineStats struct {
	Published       uint64 // events published
	Frames          uint64 // frames queued for connections
	SlowDisconnects uint64 // connections disconnected as too slow
	Connections     int    // open connections
	Subscriptions   int    // subscriptions of open connections
	Keyed           int    // those of them indexed by key
}

// Stats returns the engine's counters.
func (e *Engine) Stats() EngineStats {
	s := EngineStats{Published: e.published.Load(), Frames: e.frames.Load(), SlowDisconnects: e.disconnects.Load()}
	e.conns.Range(func(_, _ any) bool { s.Connections++; return true })
	s.Subscriptions = int(e.subscriptions.Load())
	for _, x := range *e.index.Load() {
		s.Keyed += int(x.keyed.Load())
	}
	return s
}

// Connect opens a connection. Its writer reads frames with Take when Ready
// signals, and calls Close when it is done.
func (e *Engine) Connect() *Conn {
	c := &Conn{engine: e, ready: make(chan struct{}, 1), done: make(chan struct{}), subs: make(map[string]*subscription)}
	e.conns.Store(c, struct{}{})
	if e.closed.Load() { // closed meanwhile: failAll may have missed c
		c.fail(ErrConnClosed)
	}
	return c
}

// Conn is a client connection: its subscriptions and its queue of frames.
type Conn struct {
	engine *Engine
	ready  chan struct{} // signalled when frames are queued
	done   chan struct{} // closed when the connection fails or closes

	mu    sync.Mutex
	queue []Frame
	err   error
	subs  map[string]*subscription
	// space, when a catch-up waits for room in the queue, is closed and
	// cleared by Take, which wakes every one waiting.
	space chan struct{}
}

// Subscribe subscribes the connection to a topic as id, receiving the
// events sel selects. With replay > 0 the last replay matching events of
// the engine's history are queued first, ahead of every later event.
func (c *Conn) Subscribe(id, topicName string, sel Selector, replay int) error {
	e := c.engine
	if replay > 0 {
		// Hold publishing so that no event falls between the replay and
		// the subscription.
		e.pubMu.Lock()
		defer e.pubMu.Unlock()
	}
	e.mu.Lock()
	t, ok := e.topics[topicName]
	e.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownTopic, topicName)
	}
	match := sel.Match
	s := &subscription{conn: c, id: id, topic: topicName, match: match, tag: sel.Tag, keys: indexKeys(sel.Keys)}
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	if _, dup := c.subs[id]; dup {
		c.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrDuplicateSub, id)
	}
	c.subs[id] = s
	c.mu.Unlock()

	if replay > 0 {
		var frames []Frame
		for i := 0; i < len(e.history); i++ {
			ev := e.history[(e.histAt+i)%len(e.history)]
			if ev == nil || ev.Type() != t.eventType || (match != nil && !match(ev)) {
				continue
			}
			if f, ok := t.frame(ev); ok {
				f.Sub, f.sub = id, s
				frames = append(frames, f)
			}
		}
		if len(frames) > replay {
			frames = frames[len(frames)-replay:]
		}
		for _, f := range frames {
			c.push(f)
		}
	}
	e.register(s, t)
	return nil
}

// Unsubscribe ends subscription id; its queued frames are not returned.
func (c *Conn) Unsubscribe(id string) {
	c.mu.Lock()
	s, ok := c.subs[id]
	delete(c.subs, id)
	c.mu.Unlock()
	if ok {
		if s.cancel != nil {
			s.cancel()
		}
		c.engine.unregister(s)
	}
}

// Ready is signalled when frames may be queued.
func (c *Conn) Ready() <-chan struct{} { return c.ready }

// Done is closed when the connection failed or was closed; Take returns
// the reason.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Take returns the queued frames of current subscriptions, oldest first,
// and empties the queue. After the connection failed or closed it returns
// the reason instead (a *SlowError for a slow connection).
func (c *Conn) Take() ([]Frame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	out := make([]Frame, 0, len(c.queue))
	for _, f := range c.queue {
		s, ok := c.subs[f.Sub]
		if !ok || s != f.sub {
			continue
		}
		f.Tag = s.tag
		out = append(out, f)
		if f.Err != nil {
			delete(c.subs, f.Sub) // failSubscription took it out of the index
		}
	}
	// The taken frames are in out, a copy: clear the queue so its backing
	// array does not keep their payloads alive until it is overwritten.
	clear(c.queue)
	c.queue = c.queue[:0]
	if c.space != nil {
		close(c.space)
		c.space = nil
	}
	return out, nil
}

// Close ends the connection and its subscriptions.
func (c *Conn) Close() { c.fail(ErrConnClosed) }

// push queues a frame without waiting; a full queue fails the connection.
func (c *Conn) push(f Frame) bool {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return false
	}
	if len(c.queue) >= c.engine.cfg.Buffer {
		c.mu.Unlock()
		c.engine.disconnects.Add(1)
		c.fail(&SlowError{ResumeFrom: f.Seq})
		return false
	}
	c.queue = append(c.queue, f)
	c.mu.Unlock()
	select {
	case c.ready <- struct{}{}:
	default:
	}
	return true
}

// fail ends the connection with err, once, and takes its subscriptions out
// of the index.
func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	var slow *SlowError
	if errors.As(err, &slow) && slow.ResumeFrom != 0 {
		// A copy: the engine gives one error to every connection it fails.
		err = &SlowError{ResumeFrom: c.lowestUndelivered(slow.ResumeFrom)}
	}
	c.err = err
	c.queue = nil
	subs := c.subs
	c.subs = make(map[string]*subscription)
	close(c.done)
	c.mu.Unlock()
	c.engine.conns.Delete(c)
	for _, s := range subs {
		if s.cancel != nil {
			s.cancel()
		}
	}
	if len(subs) > 0 {
		c.engine.unregister(slices.Collect(maps.Values(subs))...)
	}
}

// lowestUndelivered returns the lowest of from and the sequences that the
// connection still owes its client: those queued, and the position of every
// subscription still reading the outbox or ended before the client was told.
// The events such a subscription holds are all at or after its position.
// Frames Take returned are not counted: the writer sends them before it asks
// again and learns of the failure. c.mu is held.
func (c *Conn) lowestUndelivered(from uint64) uint64 {
	lowest := func(seq uint64) {
		if seq != 0 {
			from = min(from, seq)
		}
	}
	for _, f := range c.queue {
		if c.subs[f.Sub] == f.sub {
			lowest(f.Seq)
		}
	}
	for _, s := range c.subs {
		if s.catching || s.failed {
			lowest(s.next)
		}
	}
	return from
}
