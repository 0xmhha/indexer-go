package graphql

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/stream"
)

// Rendering a "next" message of a connection with payloadFormat "graphql".
//
// Reads and executions run on goroutines of the server's renderGroup, not on
// the writer that asked first: they are shared, so a connection that ends must
// not fail them for the others, and a writer must be able to stop waiting.
// They read with the values of a connection's request (the API's reserved
// reader), inside query snapshots, under the execution time limit, and end
// with the server.
//
// The event's data is read once, in a snapshot of its own that is released
// before any execution: an execution never waits for that read while it holds
// a reader the read needs.

// renderGroup runs the reads and executions of a server's subscriptions. The
// zero value is ready.
type renderGroup struct {
	mu      sync.Mutex
	ctx     context.Context // ends with stop
	cancel  context.CancelFunc
	stopped bool
	running sync.WaitGroup
}

// start runs fn on a goroutine of the group, false once the group stopped.
// The context has the values of values and ends with the group.
func (g *renderGroup) start(values context.Context, fn func(context.Context)) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return false
	}
	if g.ctx == nil {
		g.ctx, g.cancel = context.WithCancel(context.Background())
	}
	lifetime := g.ctx
	g.running.Add(1)
	go func() {
		defer g.running.Done()
		ctx, cancel := context.WithCancel(values)
		defer cancel()
		defer context.AfterFunc(lifetime, cancel)()
		fn(ctx)
	}()
	return true
}

// stop cancels what runs and lets nothing more start; wait returns once it
// ended.
func (g *renderGroup) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped = true
	if g.cancel != nil {
		g.cancel()
	}
}

func (g *renderGroup) wait() { g.running.Wait() }

// flight is one read or execution that several ask for. Its results are set
// before done is closed.
type flight struct {
	done     chan struct{}
	source   interface{}
	data     []byte // of an execution
	err      error  // of a read
	panicked bool
}

// sharedEvent is one event of one kind, for the connections of the format.
type sharedEvent struct {
	kind  string
	event events.Event
	// value is the payload of a connection without the format.
	value interface{}
	seq   uint64

	mu      sync.Mutex
	load    *flight                       // the event's data; nil until asked for and after a failed read
	renders map[[sha256.Size]byte]*flight // one per distinct plan
}

// newSharedEvent returns false for an event the kind does not deliver.
func newSharedEvent(kind string, ev events.Event) (*sharedEvent, bool) {
	value, ok := subscriptionValue(kind, ev)
	if !ok {
		return nil, false
	}
	return &sharedEvent{kind: kind, event: ev, value: value, seq: events.SequenceOf(ev)}, true
}

func sharedEncoder(kind string) stream.SharedEncoder {
	return func(ev events.Event) (any, bool) {
		shared, ok := newSharedEvent(kind, ev)
		return shared, ok
	}
}

// rendered is the message of one event for one subscription: nothing, the
// payload of a "next" message, or a failure that ends the subscription.
type rendered struct {
	data   []byte
	failed bool
}

// render returns the "next" payload of the event for the plan, executing once
// for all plans of its identity. It returns nothing when ctx, the
// subscription's, or the server ends first.
func (p *subscriptionPlan) render(ctx, values context.Context, group *renderGroup, shared *sharedEvent) rendered {
	if ctx.Err() != nil {
		return rendered{}
	}
	shared.mu.Lock()
	f := shared.renders[p.identity]
	if f == nil {
		f = &flight{done: make(chan struct{})}
		if !group.start(values, func(run context.Context) { p.execution(run, values, group, shared, f) }) {
			shared.mu.Unlock()
			return rendered{}
		}
		if shared.renders == nil {
			shared.renders = map[[sha256.Size]byte]*flight{}
		}
		shared.renders[p.identity] = f
	}
	shared.mu.Unlock()
	select {
	case <-f.done:
		return rendered{data: f.data, failed: f.panicked}
	case <-ctx.Done():
		return rendered{}
	}
}

// recovered turns a panic of a read or execution into the flight's failure
// and logs it once.
func (p *subscriptionPlan) recovered(f *flight, what string) {
	if v := recover(); v != nil {
		f.panicked = true
		p.handler.logger.Error("subscription "+what+" panicked", zap.String("type", p.kind), zap.Any("panic", v),
			zap.Stack("stack"))
	}
}

// limit is the time one read or execution may take.
func (h *Handler) renderLimit() time.Duration {
	if h.limits.MaxExecutionTime > 0 {
		return h.limits.MaxExecutionTime
	}
	return defaultRenderWait
}

// execution runs the render flight f.
func (p *subscriptionPlan) execution(ctx, values context.Context, group *renderGroup, shared *sharedEvent, f *flight) {
	failed := false
	defer func() {
		// A failure is not kept: a later subscription tries again. A panic
		// is: the same event would panic and be logged again.
		if failed {
			shared.mu.Lock()
			delete(shared.renders, p.identity)
			shared.mu.Unlock()
		}
		close(f.done)
	}()
	defer p.recovered(f, "execution")

	load := p.loaded(values, group, shared)
	if load == nil {
		return // the server stopped
	}
	select {
	case <-load.done:
	case <-ctx.Done():
		return
	}
	if load.panicked {
		f.panicked = true
		return
	}

	h := p.handler
	limit := h.renderLimit()
	run, cancel := context.WithTimeoutCause(ctx, limit, errExecutionTimeLimit)
	defer cancel()
	var result *graphql.Result
	err := load.err
	overtime := errors.Is(err, errExecutionTimeLimit)
	if err == nil {
		err = port.WithQuerySnapshot(run, h.schema.storage, func(view context.Context) error {
			result = p.execute(h.schema.withLoaders(view), map[string]interface{}{p.kind: load.source})
			return nil
		})
		// Whatever was answered once the limit ended it is discarded, as
		// for a query.
		overtime = errors.Is(context.Cause(run), errExecutionTimeLimit)
	}
	if ctx.Err() != nil {
		return // the server stopped
	}
	switch {
	case overtime:
		result, failed = h.timedOut(limit), true
	case err != nil:
		result, failed = h.publicErrors(&graphql.Result{Errors: gqlerrors.FormatErrors(err)}), true
	default:
		result = h.publicErrors(p.doc.locate(result))
	}
	if shared.seq != 0 {
		result.Extensions = map[string]interface{}{"sequence": shared.seq}
	}
	data, err := json.Marshal(result)
	if err != nil {
		h.logger.Error("failed to encode a subscription result", zap.String("type", p.kind),
			zap.Error(publicerror.Log(err)))
		f.panicked = true // the subscription cannot be answered
		return
	}
	f.data = data
}

// loaded returns the flight reading the event's data, starting one when
// there is none; nil once the group stopped.
func (p *subscriptionPlan) loaded(values context.Context, group *renderGroup, shared *sharedEvent) *flight {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if shared.load != nil {
		return shared.load
	}
	f := &flight{done: make(chan struct{})}
	if !group.start(values, func(ctx context.Context) { p.read(ctx, shared, f) }) {
		return nil
	}
	shared.load = f
	return f
}

// read runs the load flight f in a query snapshot of its own.
func (p *subscriptionPlan) read(ctx context.Context, shared *sharedEvent, f *flight) {
	defer func() {
		if f.err != nil {
			shared.mu.Lock()
			shared.load = nil // a later subscription reads again
			shared.mu.Unlock()
		}
		close(f.done)
	}()
	defer p.recovered(f, "read")

	h := p.handler
	run, cancel := context.WithTimeoutCause(ctx, h.renderLimit(), errExecutionTimeLimit)
	defer cancel()
	f.err = port.WithQuerySnapshot(run, h.schema.storage, func(view context.Context) error {
		var err error
		f.source, err = h.schema.subscriptionSource(view, shared)
		return err
	})
	if errors.Is(context.Cause(run), errExecutionTimeLimit) {
		f.err = errExecutionTimeLimit
	}
}
