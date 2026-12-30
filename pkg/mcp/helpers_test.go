package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	waitFor    = 5 * time.Second
)

// fakeTool runs fn; its arguments follow input.
type fakeTool struct {
	name   string
	input  Arguments
	output *Schema
	fn     func(context.Context, Principal, json.RawMessage) (any, error)
}

func (f fakeTool) Spec() ToolSpec {
	input := f.input
	if input == nil {
		input = &Schema{Type: TypeObject, Properties: map[string]*Schema{
			"text": {Type: TypeString, MaxLength: 100000},
		}}
	}
	return ToolSpec{Name: f.name, Title: f.name, Description: "a test tool", Input: input, Output: f.output}
}

func (f fakeTool) Call(ctx context.Context, p Principal, args json.RawMessage) (any, error) {
	return f.fn(ctx, p, args)
}

func echoTool() Tool {
	return fakeTool{name: "echo", fn: func(_ context.Context, p Principal, args json.RawMessage) (any, error) {
		return map[string]any{"arguments": args, "label": p.Label}, nil
	}}
}

// blockTool waits for its context and reports when it starts and ends.
func blockTool(started, ended chan struct{}) Tool {
	return fakeTool{name: "block", fn: func(ctx context.Context, _ Principal, _ json.RawMessage) (any, error) {
		started <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
		return nil, ctx.Err()
	}}
}

type fakeResource struct {
	uri  string
	text string
	err  error
}

func (f fakeResource) Spec() ResourceSpec {
	return ResourceSpec{URI: f.uri, Name: "doc", MIMEType: "text/plain"}
}

func (f fakeResource) Read(context.Context, Principal) (string, error) { return f.text, f.err }

type fakeTemplate struct{}

func (fakeTemplate) Spec() TemplateSpec {
	return TemplateSpec{URITemplate: "test://item/{id}/abi", Name: "abi", MIMEType: "application/json"}
}

func (fakeTemplate) Read(_ context.Context, _ Principal, vars map[string]string) (string, error) {
	if vars["id"] == "gone" {
		return "", ErrResourceNotFound
	}
	return vars["id"], nil
}

type fakePrompt struct{}

func (fakePrompt) Spec() PromptSpec {
	return PromptSpec{Name: "explain", Description: "explains", Arguments: []PromptArgument{{Name: "tx", Required: true}, {Name: "note"}}}
}

func (fakePrompt) Get(_ context.Context, _ Principal, args map[string]string) ([]PromptMessage, error) {
	return []PromptMessage{{Role: RoleUser, Text: "explain " + args["tx"]}}, nil
}

func newServer(t testing.TB, cfg Config) *Server {
	t.Helper()
	cfg.Name, cfg.Version = "indexer", "test"
	s, err := New(cfg)
	require.NoError(t, err)
	return s
}

func fixtureConfig() Config {
	return Config{
		Tools:     []Tool{echoTool()},
		Resources: []Resource{fakeResource{uri: "test://doc", text: "hello"}},
		Templates: []ResourceTemplate{fakeTemplate{}},
		Prompts:   []Prompt{fakePrompt{}},
		Logger:    zap.NewNop(),
	}
}

// stdioSession is a client of ServeStdio over in-memory pipes.
type stdioSession struct {
	t      testing.TB
	in     *io.PipeWriter
	lines  chan string
	done   chan error
	cancel context.CancelFunc
}

func serve(t testing.TB, s *Server) *stdioSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	c := &stdioSession{t: t, in: inW, lines: make(chan string, 1024), done: make(chan error, 1), cancel: cancel}
	go func() {
		c.done <- s.ServeStdio(ctx, inR, outW, Principal{Label: "local"})
		_ = outW.Close()
	}()
	go func() {
		defer close(c.lines)
		r := bufio.NewReader(outR)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			c.lines <- strings.TrimSuffix(line, "\n")
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = inW.Close()
		_ = outR.Close()
	})
	return c
}

func (c *stdioSession) send(line string) {
	c.t.Helper()
	_, err := io.WriteString(c.in, line+"\n")
	require.NoError(c.t, err)
}

func (c *stdioSession) recv() map[string]any {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		require.True(c.t, ok, "output closed")
		var m map[string]any
		require.NoError(c.t, json.Unmarshal([]byte(line), &m), line)
		require.Equal(c.t, "2.0", m["jsonrpc"], line)
		return m
	case <-time.After(waitFor):
		c.t.Fatal("no answer")
		return nil
	}
}

func (c *stdioSession) ask(line string) map[string]any {
	c.t.Helper()
	c.send(line)
	return c.recv()
}

// end closes the input and returns what ServeStdio returned, failing if it
// wrote anything more.
func (c *stdioSession) end() error {
	c.t.Helper()
	_ = c.in.Close()
	return c.wait()
}

func (c *stdioSession) wait() error {
	c.t.Helper()
	select {
	case err := <-c.done:
		for line := range c.lines {
			c.t.Errorf("unexpected output: %s", line)
		}
		return err
	case <-time.After(waitFor):
		c.t.Fatal("ServeStdio did not return")
		return errors.New("stuck")
	}
}

func resultOf(t testing.TB, m map[string]any) map[string]any {
	t.Helper()
	r, ok := m["result"].(map[string]any)
	require.True(t, ok, "not a result: %v", m)
	return r
}

func errorCode(t testing.TB, m map[string]any) int {
	t.Helper()
	e, ok := m["error"].(map[string]any)
	require.True(t, ok, "not an error: %v", m)
	return int(e["code"].(float64))
}

func wait(t testing.TB, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(waitFor):
		t.Fatal(what)
	}
}
