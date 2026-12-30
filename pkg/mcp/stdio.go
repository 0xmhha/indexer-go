package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// incoming is one line of the input, or the end of it.
type incoming struct {
	line    []byte
	tooLong bool
	err     error
}

// call is a request that is running or waiting.
type call struct {
	cancel    context.CancelFunc
	cancelled bool
}

// stdio is one connection over a pair of streams.
type stdio struct {
	s         *Server
	principal Principal
	out       io.Writer
	// stop ends the connection.
	stop context.CancelFunc
	// initialized is read and written by the dispatching goroutine only.
	initialized bool

	// writing serializes the answers, which are written whole.
	writing sync.Mutex
	calls   sync.WaitGroup

	mu      sync.Mutex
	running map[string]*call // by request id
	pending int
	closed  bool // no further call starts
	failure error
}

// ServeStdio serves one client that writes one message per line to in and
// reads one answer per line from out; nothing else may be written there. Calls
// run at once and are canceled by notifications/cancelled.
//
// When in ends, the calls that started have the grace period to be answered.
// It returns nil when in ends or ctx does, canceling the calls that still run,
// and the error when reading or writing fails. When it ends it closes in if in is
// an io.Closer, and out too if an answer is not taken within the grace period.
// A read or write that closing does not interrupt leaves its goroutine behind.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer, p Principal) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &stdio{s: s, principal: p, out: out, stop: cancel, running: map[string]*call{}}

	lines := make(chan incoming)
	go readLines(ctx, in, s.limits.MaxLineBytes, lines)
	dispatched := make(chan struct{})
	go func() {
		defer close(dispatched)
		c.dispatch(ctx, lines)
	}()
	select {
	case <-dispatched:
	case <-ctx.Done():
	}
	cancel()
	if closer, ok := in.(io.Closer); ok {
		_ = closer.Close()
	}

	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	idle := make(chan struct{})
	go func() {
		<-dispatched
		c.calls.Wait()
		close(idle)
	}()
	if !within(idle, s.limits.ShutdownGrace) {
		if closer, ok := out.(io.Closer); ok {
			_ = closer.Close()
		}
		if !within(idle, s.limits.ShutdownGrace) {
			s.logger.Warn("MCP: calls or output still busy at the end")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failure
}

func within(done <-chan struct{}, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// readLines sends the lines of in until it fails or ctx ends.
func readLines(ctx context.Context, in io.Reader, limit int, lines chan<- incoming) {
	r := bufio.NewReader(in)
	for {
		next := readLine(r, limit)
		select {
		case lines <- next:
		case <-ctx.Done():
			return
		}
		if next.err != nil {
			return
		}
	}
}

// readLine reads one line. A line over limit bytes, not counting the "\n" or
// "\r\n" that ends it, is read to its end without being kept.
func readLine(r *bufio.Reader, limit int) incoming {
	var out incoming
	for {
		chunk, err := r.ReadSlice('\n')
		if !out.tooLong {
			out.line = append(out.line, chunk...)
			if textLen(out.line) > limit {
				out.line, out.tooLong = nil, true
			}
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			out.err = err
			return out
		}
	}
}

// textLen is the length of line without its ending. It looks at the last two
// bytes only, as it runs for every chunk of a line.
func textLen(line []byte) int {
	n := len(line)
	if n > 0 && line[n-1] == '\n' {
		n--
	}
	if n > 0 && line[n-1] == '\r' {
		n--
	}
	return n
}

// dispatch handles the lines in order. What reaches a backend runs on its own
// goroutine; the rest is answered here, so that initialize takes effect before
// the next line.
func (c *stdio) dispatch(ctx context.Context, lines <-chan incoming) {
	for {
		var next incoming
		select {
		case next = <-lines:
		case <-ctx.Done():
			return
		}
		switch {
		case next.tooLong:
			reply := c.s.refuse(nil, invalidRequest(fmt.Sprintf("invalid request: a message is at most %d bytes", c.s.limits.MaxLineBytes)))
			c.write(reply.Data)
		case len(bytes.TrimSpace(next.line)) > 0:
			c.handle(ctx, ParseMessage(next.line))
		}
		if next.err != nil {
			if errors.Is(next.err, io.EOF) {
				c.drain(ctx)
			} else {
				c.fail(ctx, fmt.Errorf("mcp: read: %w", next.err))
			}
			return
		}
	}
}

// drain waits for the started calls to be answered, for the grace period at
// most and no longer than the connection lasts. Only the dispatching goroutine
// starts calls, so none is added while it waits.
func (c *stdio) drain(ctx context.Context) {
	answered := make(chan struct{})
	go func() {
		c.calls.Wait()
		close(answered)
	}()
	timer := time.NewTimer(c.s.limits.ShutdownGrace)
	defer timer.Stop()
	select {
	case <-answered:
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (c *stdio) handle(ctx context.Context, m *Message) {
	if m.silent {
		if m.Method == methodCancelled {
			c.cancelCall(m.params["requestId"])
		}
		return
	}
	if m.failure == nil && reachesBackend(m.Method) {
		c.start(ctx, m)
		return
	}
	reply := c.s.Handle(ctx, c.principal, m, c.initialized)
	if _, current := m.ProtocolVersion(); !current && m.Method == methodInitialize && reply.Code == 0 {
		c.initialized = true
	}
	c.write(reply.Data)
}

// start runs a call on its own goroutine.
func (c *stdio) start(ctx context.Context, m *Message) {
	key := string(m.id)
	callCtx, cancel := context.WithCancel(ctx)
	this := &call{cancel: cancel}

	c.mu.Lock()
	var refusal *Error
	_, inUse := c.running[key]
	switch {
	case c.closed:
		c.mu.Unlock()
		cancel()
		return
	case inUse:
		refusal = invalidRequest("invalid request: the id is that of a request in progress")
	case c.pending >= c.s.limits.MaxPending:
		refusal = &Error{Code: CodeInternal, Message: "too many requests in progress"}
	default:
		c.running[key] = this
		c.pending++
		c.calls.Add(1)
	}
	c.mu.Unlock()
	if refusal != nil {
		cancel()
		id := m.id
		if inUse {
			// With the id it would be taken for the answer of the first.
			id = nil
		}
		c.write(c.s.refuse(id, refusal).Data)
		return
	}

	initialized := c.initialized
	go func() {
		defer c.calls.Done()
		defer cancel()
		reply := c.s.Handle(callCtx, c.principal, m, initialized)
		// A call the end of the connection interrupted has no answer.
		ended := ctx.Err() != nil

		c.writing.Lock()
		defer c.writing.Unlock()
		c.mu.Lock()
		cancelled := this.cancelled
		if c.running[key] == this {
			delete(c.running, key)
		}
		c.pending--
		c.mu.Unlock()
		if !cancelled && !ended {
			c.writeLocked(reply.Data)
		}
	}()
}

// cancelCall cancels the call of a request id and frees the id. An unknown id
// is ignored.
func (c *stdio) cancelCall(requestID any) {
	key := string(encodeID(requestID))
	c.mu.Lock()
	defer c.mu.Unlock()
	if running, ok := c.running[key]; ok {
		running.cancelled = true
		running.cancel()
		delete(c.running, key)
	}
}

func (c *stdio) write(data []byte) {
	c.writing.Lock()
	defer c.writing.Unlock()
	c.writeLocked(data)
}

// writeLocked writes one answer; writing is held.
func (c *stdio) writeLocked(data []byte) {
	if data == nil {
		return
	}
	c.mu.Lock()
	failed := c.failure != nil
	c.mu.Unlock()
	if failed {
		return
	}
	line := append(data[:len(data):len(data)], '\n')
	if _, err := c.out.Write(line); err != nil {
		c.fail(context.Background(), fmt.Errorf("mcp: write: %w", err))
	}
}

// fail keeps the first failure of a connection that is not already ending, and
// ends it.
func (c *stdio) fail(ctx context.Context, err error) {
	c.mu.Lock()
	if c.failure == nil && !c.closed && ctx.Err() == nil {
		c.failure = err
	}
	c.mu.Unlock()
	c.stop()
}
