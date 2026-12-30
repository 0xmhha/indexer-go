package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func callLine(id, name string) string {
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"` + name + `",` + modernMeta + `}}`
}

func toolText(t testing.TB, m map[string]any) (string, bool) {
	t.Helper()
	r := resultOf(t, m)
	isError, _ := r["isError"].(bool)
	return r["content"].([]any)[0].(map[string]any)["text"].(string), isError
}

func tool(name string, fn func(context.Context) (any, error)) Tool {
	return fakeTool{name: name, fn: func(ctx context.Context, _ Principal, _ json.RawMessage) (any, error) { return fn(ctx) }}
}

func TestToolFailures(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	secret := errors.New("dial db.internal:5432: refused")
	cfg := Config{
		Logger: zap.New(core),
		Tools: []Tool{
			tool("store", func(context.Context) (any, error) { return nil, &port.StoreError{Cause: secret} }),
			tool("input", func(context.Context) (any, error) { return nil, errors.New("height is above the head") }),
			tool("panic", func(context.Context) (any, error) { panic("secret value") }),
			tool("slow", func(ctx context.Context) (any, error) { <-ctx.Done(); return nil, ctx.Err() }),
			tool("big", func(context.Context) (any, error) {
				return map[string]string{"v": strings.Repeat("x", 70<<10)}, nil
			}),
			tool("list", func(context.Context) (any, error) { return []int{1}, nil }),
		},
		Resources: []Resource{
			fakeResource{uri: "test://broken", err: &port.StoreError{Cause: secret}},
			fakeResource{uri: "test://big", text: strings.Repeat("x", 70<<10)},
		},
		Limits: Limits{CallTimeout: 50 * time.Millisecond},
	}
	c := serve(t, newServer(t, cfg))
	for name, want := range map[string]string{
		"store": "internal error",
		"input": "height is above the head",
		"slow":  "the call exceeded its time limit",
		"big":   "the answer is larger than 65536 bytes; ask for less",
	} {
		text, isError := toolText(t, c.ask(callLine("1", name)))
		require.True(t, isError, name)
		require.Equal(t, want, text, name)
	}
	for _, name := range []string{"panic", "list"} {
		m := c.ask(callLine("2", name))
		require.Equal(t, -32603, errorCode(t, m), name)
		require.Equal(t, "internal error", m["error"].(map[string]any)["message"], name)
	}
	for _, uri := range []string{"test://broken", "test://big"} {
		m := c.ask(`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"` + uri + `",` + modernMeta + `}}`)
		require.Equal(t, -32603, errorCode(t, m), uri)
		require.NotContains(t, m["error"].(map[string]any)["message"], "db.internal", uri)
	}
	require.NoError(t, c.end())

	causes := 0
	for _, e := range logs.All() {
		if f, ok := e.ContextMap()["error"].(string); ok && strings.Contains(f, "db.internal") {
			causes++
		}
	}
	require.Equal(t, 2, causes, "each cause is logged once: %v", logs.All())
}

func TestCancellation(t *testing.T) {
	started, ended := make(chan struct{}, 2), make(chan struct{}, 2)
	cfg := fixtureConfig()
	cfg.Tools = append(cfg.Tools, blockTool(started, ended))
	c := serve(t, newServer(t, cfg))

	c.send(callLine("7", "block"))
	wait(t, started, "call did not start")
	// The id as a string is another request.
	c.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"7"}}`)
	require.Equal(t, float64(1), c.ask(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)["id"])
	require.Empty(t, ended)

	// An id in use is refused, without the id so that it is not taken for
	// the answer of the running call.
	m := c.ask(callLine("7", "block"))
	require.Equal(t, -32600, errorCode(t, m))
	require.NotContains(t, m, "id")

	c.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7,"reason":"stop"}}`)
	wait(t, ended, "call was not canceled")
	require.Equal(t, float64(2), c.ask(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)["id"])
	// The id is free again.
	require.Equal(t, float64(7), c.ask(callLine("7", "echo"))["id"])
	require.NoError(t, c.end())
}

func TestCallsRunAtOnceWithinBounds(t *testing.T) {
	started, ended := make(chan struct{}, 8), make(chan struct{}, 8)
	cfg := fixtureConfig()
	cfg.Tools = append(cfg.Tools, blockTool(started, ended))
	cfg.Limits = Limits{MaxConcurrent: 2, MaxPending: 3, ShutdownGrace: 50 * time.Millisecond}
	c := serve(t, newServer(t, cfg))

	for _, id := range []string{"1", "2"} {
		c.send(callLine(id, "block"))
		wait(t, started, "call did not start: "+id)
	}
	c.send(callLine("3", "block"))
	m := c.ask(callLine("4", "block"))
	require.Equal(t, -32603, errorCode(t, m))
	require.Equal(t, float64(4), m["id"])
	require.Empty(t, started, "the third call waits for a slot")

	for _, id := range []string{"1", "2"} {
		c.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":` + id + `}}`)
	}
	wait(t, started, "third call")
	// A call still running after the grace at the end of input is canceled
	// and not answered.
	require.NoError(t, c.end())
	require.Len(t, ended, 3)
}

func TestContextEndStopsServing(t *testing.T) {
	started, ended := make(chan struct{}, 1), make(chan struct{}, 1)
	cfg := fixtureConfig()
	cfg.Tools = append(cfg.Tools, blockTool(started, ended))
	c := serve(t, newServer(t, cfg))
	c.send(callLine("1", "block"))
	wait(t, started, "call did not start")
	c.cancel()
	require.NoError(t, c.wait())
	require.Len(t, ended, 1)
}

// Answers from calls that end together are written whole, one at a time.
func TestConcurrentAnswersAreWhole(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Limits = Limits{MaxConcurrent: 8, MaxPending: 64}
	c := serve(t, newServer(t, cfg))
	const calls = 50
	text := strings.Repeat("y", 8<<10)
	seen := map[float64]bool{}
	for i := range calls {
		id, err := json.Marshal(i)
		require.NoError(t, err)
		c.send(`{"jsonrpc":"2.0","id":` + string(id) + `,"method":"tools/call","params":{"name":"echo","arguments":{"text":"` + text + `"},` + modernMeta + `}}`)
	}
	for range calls {
		seen[c.recv()["id"].(float64)] = true
	}
	require.Len(t, seen, calls)
	require.NoError(t, c.end())
}

// blockedOutput tells when the first write starts. Nothing reads it, so the
// write returns only when it is closed.
type blockedOutput struct {
	*io.PipeWriter
	once     sync.Once
	writing  chan struct{}
	returned chan struct{}
}

func (b *blockedOutput) Write(p []byte) (int, error) {
	b.once.Do(func() { close(b.writing) })
	defer close(b.returned)
	return b.PipeWriter.Write(p)
}

// A client that stops reading does not hold up the end of the server.
func TestBlockedOutputDoesNotHoldShutdown(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Limits = Limits{ShutdownGrace: 20 * time.Millisecond}
	s := newServer(t, cfg)
	// An answer written by the dispatcher and one written by a call.
	for name, line := range map[string]string{
		"ping": `{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		"call": callLine("1", "echo"),
	} {
		for _, end := range []string{"context", "input"} {
			if name == "ping" && end == "input" {
				continue // the dispatcher that is writing reads no end of input
			}
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			out := &blockedOutput{PipeWriter: outW, writing: make(chan struct{}), returned: make(chan struct{})}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- s.ServeStdio(ctx, inR, out, Principal{}) }()
			_, err := io.WriteString(inW, line+"\n")
			require.NoError(t, err)
			wait(t, out.writing, "nothing written")
			if end == "context" {
				cancel()
			} else {
				require.NoError(t, inW.Close())
			}
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(waitFor):
				t.Fatal("blocked output held the shutdown: " + name + " " + end)
			}
			wait(t, out.returned, "the write was left blocked: "+name+" "+end)
			cancel()
			_ = outR.Close()
			_ = inW.Close()
		}
	}
}

func TestOutputFailureEndsServing(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	require.NoError(t, outR.Close())
	s := newServer(t, fixtureConfig())
	done := make(chan error, 1)
	go func() { done <- s.ServeStdio(context.Background(), inR, outW, Principal{}) }()
	_, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	require.NoError(t, err)
	select {
	case err := <-done:
		require.ErrorIs(t, err, io.ErrClosedPipe)
	case <-time.After(waitFor):
		t.Fatal("still serving")
	}
	_ = inW.Close()
}

// A call that gets no slot in its time is a failure of the call.
func TestNoSlotInTime(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	held := tool("held", func(context.Context) (any, error) {
		close(started)
		<-release
		return map[string]any{}, nil
	})
	cfg := Config{Tools: []Tool{held, echoTool()}, Limits: Limits{MaxConcurrent: 1, CallTimeout: 30 * time.Millisecond}}
	c := serve(t, newServer(t, cfg))
	c.send(callLine("1", "held"))
	wait(t, started, "call did not start")
	text, isError := toolText(t, c.ask(callLine("2", "echo")))
	require.True(t, isError)
	require.Equal(t, "the server is busy; try again", text)
	close(release)
	require.Equal(t, float64(1), c.recv()["id"])
	require.NoError(t, c.end())
}
