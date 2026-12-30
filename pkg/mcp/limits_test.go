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
)

// A line ends with at most one "\n" and one "\r"; any other byte counts.
func TestLineLimit(t *testing.T) {
	read := func(input string) incoming {
		return readLine(bufio.NewReaderSize(strings.NewReader(input), 16), 4)
	}
	for _, input := range []string{"abcd\n", "abcd\r\n", "abcd", "abcd\r"} {
		require.False(t, read(input).tooLong, "%q", input)
	}
	for _, input := range []string{"abcde\n", "abcd\r\r\n", "abcd\r\r\r\n", "abcd\n"[:4] + "\r\r", "abcd\rx\n"} {
		require.True(t, read(input).tooLong, "%q", input)
	}
	returns := read(strings.Repeat("\r", 1<<20))
	require.True(t, returns.tooLong)
	require.Zero(t, cap(returns.line))
}

// sleepTool answers after a while, unless it is canceled first.
func sleepTool() Tool {
	return tool("sleep", func(ctx context.Context) (any, error) {
		select {
		case <-time.After(20 * time.Millisecond):
			return map[string]any{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
}

// Piped input is answered in whole before the server ends.
func TestEndOfInputAnswersStartedCalls(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Tools = append(cfg.Tools, sleepTool())
	s := newServer(t, cfg)
	for range 5 {
		c := serve(t, s)
		ids := []string{"1", "2", "3", "4", "5", "6"}
		for _, id := range ids {
			c.send(callLine(id, "sleep"))
		}
		require.NoError(t, c.in.Close())
		for range ids {
			_, isError := toolText(t, c.recv())
			require.False(t, isError)
		}
		require.NoError(t, c.wait())
	}
}

func TestCallIgnoringItsContextDoesNotHoldTheEnd(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	cfg := fixtureConfig()
	cfg.Limits.ShutdownGrace = 20 * time.Millisecond
	cfg.Tools = append(cfg.Tools, tool("stuck", func(context.Context) (any, error) {
		started <- struct{}{}
		<-release
		return map[string]any{}, nil
	}))
	c := serve(t, newServer(t, cfg))
	c.send(callLine("1", "stuck"))
	wait(t, started, "call did not start")
	require.NoError(t, c.end())
}

// Only the end of the input waits for calls: the end of the context and a
// failure of a stream cancel them at once.
func TestOnlyEndOfInputWaits(t *testing.T) {
	for _, end := range []string{"context after the input", "read failure", "write failure"} {
		started, ended := make(chan struct{}, 1), make(chan struct{}, 1)
		cfg := fixtureConfig()
		cfg.Limits.ShutdownGrace = time.Minute
		cfg.Tools = append(cfg.Tools, blockTool(started, ended), sleepTool())
		s := newServer(t, cfg)

		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.ServeStdio(ctx, inR, outW, Principal{}) }()
		_, err := io.WriteString(inW, callLine("1", "block")+"\n")
		require.NoError(t, err)
		wait(t, started, "call did not start")
		boom := errors.New("boom")
		switch end {
		case "context after the input":
			require.NoError(t, inW.Close())
			time.Sleep(20 * time.Millisecond) // let the end of input be seen
			cancel()
		case "read failure":
			require.NoError(t, inW.CloseWithError(boom))
		case "write failure":
			require.NoError(t, outR.CloseWithError(boom))
			_, err = io.WriteString(inW, callLine("2", "sleep")+"\n")
			require.NoError(t, err)
			require.NoError(t, inW.Close())
		}
		select {
		case err := <-done:
			if end == "context after the input" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, boom, end)
			}
		case <-time.After(waitFor):
			t.Fatal("waited for the call: " + end)
		}
		wait(t, ended, "call was not canceled: "+end)
		cancel()
		_ = inW.Close()
		_ = outR.Close()
	}
}

func TestLongIDAndURIAreNotRepeated(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))
	for _, id := range []string{`"` + strings.Repeat("i", 254) + `"`, strings.Repeat("9", 256)} {
		require.Contains(t, c.ask(`{"jsonrpc":"2.0","id":`+id+`,"method":"ping"}`), "id")
	}
	for _, id := range []string{`"` + strings.Repeat("i", 255) + `"`, strings.Repeat("9", 257), `"` + strings.Repeat(`\n`, 200) + `"`} {
		for _, line := range []string{
			`{"jsonrpc":"2.0","id":` + id + `,"method":"ping"}`,
			`{"jsonrpc":"2.0","id":` + id + `,"method":"ping","method":"ping"}`,
		} {
			m := c.ask(line)
			require.Equal(t, -32600, errorCode(t, m), "%.40s", line)
			require.NotContains(t, m, "id", "%.40s", line)
		}
	}
	read := func(uri string) map[string]any {
		m := c.ask(`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"` + uri + `",` + modernMeta + `}}`)
		require.Equal(t, -32602, errorCode(t, m))
		return m["error"].(map[string]any)
	}
	short := "test://" + strings.Repeat("u", 1024-len("test://"))
	require.Equal(t, map[string]any{"uri": short}, read(short)["data"])
	require.NotContains(t, read(short+"u"), "data")
	require.NoError(t, c.end())
}

type rolePrompt struct{ role Role }

func (rolePrompt) Spec() PromptSpec { return PromptSpec{Name: "role"} }

func (r rolePrompt) Get(context.Context, Principal, map[string]string) ([]PromptMessage, error) {
	return []PromptMessage{{Role: RoleUser, Text: "a"}, {Role: r.role, Text: "b"}}, nil
}

func TestPromptRole(t *testing.T) {
	for role, ok := range map[Role]bool{RoleUser: true, RoleAssistant: true, "system": false, "": false} {
		cfg := fixtureConfig()
		cfg.Prompts = []Prompt{rolePrompt{role}}
		c := serve(t, newServer(t, cfg))
		m := c.ask(`{"jsonrpc":"2.0","id":1,"method":"prompts/get","params":{"name":"role",` + modernMeta + `}}`)
		if ok {
			resultOf(t, m)
		} else {
			require.Equal(t, -32603, errorCode(t, m), "%q", role)
		}
		require.NoError(t, c.end())
	}
}

func TestServerInfoOnEveryCurrentResult(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Limits.MaxAnswerBytes = 400
	c := serve(t, newServer(t, cfg))
	info := map[string]any{"name": "indexer", "version": "test"}
	for _, request := range [][2]string{
		{"server/discover", ``},
		{"tools/list", ``},
		{"resources/list", ``},
		{"resources/templates/list", ``},
		{"prompts/list", ``},
		{"tools/call", `"name":"echo",`},
		{"tools/call", `"name":"echo","arguments":{"text":"` + strings.Repeat("x", 500) + `"},`},
		{"resources/read", `"uri":"test://doc",`},
		{"prompts/get", `"name":"explain","arguments":{"tx":"1"},`},
	} {
		r := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":1,"method":"`+request[0]+`","params":{`+request[1]+modernMeta+`}}`))
		require.Equal(t, map[string]any{"io.modelcontextprotocol/serverInfo": info}, r["_meta"], request[0])
	}
	resultOf(t, c.ask(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`))
	for _, method := range []string{"ping", "tools/list"} {
		require.NotContains(t, resultOf(t, c.ask(`{"jsonrpc":"2.0","id":3,"method":"`+method+`"}`)), "_meta", method)
	}
	require.NoError(t, c.end())
}

// Calls that follow each other are not counted as pending together.
func TestPendingCallsAreReleased(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Limits.MaxPending = 2
	c := serve(t, newServer(t, cfg))
	for range 5 {
		resultOf(t, c.ask(callLine("1", "echo")))
	}
	require.NoError(t, c.end())
}

// A canceled call frees its id, and ending late it leaves the call that has
// the id now.
func TestReusedIDAfterCancel(t *testing.T) {
	started, ended := make(chan struct{}, 2), make(chan struct{}, 2)
	release := make(chan struct{})
	cfg := fixtureConfig()
	cfg.Limits.MaxPending = 2
	cfg.Tools = append(cfg.Tools, blockTool(started, ended), tool("late", func(ctx context.Context) (any, error) {
		started <- struct{}{}
		<-ctx.Done()
		<-release
		return nil, ctx.Err()
	}))
	c := serve(t, newServer(t, cfg))
	const cancel = `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`
	c.send(callLine("7", "late"))
	wait(t, started, "first call")
	c.send(cancel)
	c.send(callLine("7", "block"))
	wait(t, started, "the id was not free")
	close(release)
	// The first call has ended when there is room for another.
	require.Eventually(t, func() bool {
		return c.ask(callLine("8", "echo"))["error"] == nil
	}, waitFor, time.Millisecond)
	c.send(cancel)
	wait(t, ended, "the second call was not canceled")
	require.NoError(t, c.end())
}

func TestUpperCaps(t *testing.T) {
	l := Limits{MaxAnswerBytes: 1 << 30, CallTimeout: time.Hour}.withDefaults()
	require.Equal(t, 64<<10, l.MaxAnswerBytes)
	require.Equal(t, time.Minute, l.CallTimeout)
}

func TestPromptArgumentBounds(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))
	get := func(arguments string) map[string]any {
		return c.ask(`{"jsonrpc":"2.0","id":1,"method":"prompts/get","params":{"name":"explain","arguments":` + arguments + `,` + modernMeta + `}}`)
	}
	for _, arguments := range []string{`["1"]`, `"1"`, `1`} {
		m := get(arguments)
		require.Equal(t, -32602, errorCode(t, m), arguments)
		require.Equal(t, "arguments must be an object of strings", m["error"].(map[string]any)["message"], arguments)
	}
	resultOf(t, get(`{"tx":"`+strings.Repeat("é", 1024)+`"}`))
	require.Equal(t, -32602, errorCode(t, get(`{"tx":"`+strings.Repeat("é", 1025)+`"}`)))
	require.NoError(t, c.end())
}

func TestNestedItemsAreValidated(t *testing.T) {
	input := &Schema{Type: TypeObject, Properties: map[string]*Schema{
		"a": {Type: TypeArray, MaxItems: 1, Items: &Schema{Type: TypeArray, MaxItems: 1, Items: &Schema{Type: TypeString}}},
	}}
	_, err := New(Config{Tools: []Tool{fakeTool{name: "nested", input: input}}})
	require.ErrorContains(t, err, "nested")
}

func TestAnswerSizeBoundary(t *testing.T) {
	line := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"abc"},` + modernMeta + `}}`
	handle := func(limit int, line string) []byte {
		cfg := fixtureConfig()
		cfg.Limits.MaxAnswerBytes = limit
		return newServer(t, cfg).Handle(context.Background(), Principal{}, ParseMessage([]byte(line)), false).Data
	}
	size := len(handle(0, line))
	require.NotContains(t, string(handle(size, line)), "larger than")
	require.Contains(t, string(handle(size-1, line)), "larger than")

	for _, method := range []string{"tools/list", "resources/list", "resources/templates/list", "prompts/list", "server/discover"} {
		var m map[string]any
		require.NoError(t, json.Unmarshal(handle(1, `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{`+modernMeta+`}}`), &m))
		resultOf(t, m)
		if method == "server/discover" {
			require.Equal(t, float64(3_600_000), resultOf(t, m)["ttlMs"])
			require.Equal(t, "public", resultOf(t, m)["cacheScope"])
		}
	}
}

func TestDepthBoundary(t *testing.T) {
	nested := func(n int) []byte { return []byte(strings.Repeat("[", n) + strings.Repeat("]", n)) }
	_, err := decodeStrict(nested(32))
	require.NoError(t, err)
	_, err = decodeStrict(nested(33))
	require.ErrorIs(t, err, errDepth)
}

func TestReadFailureIsReported(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))
	boom := errors.New("boom")
	require.NoError(t, c.in.CloseWithError(boom))
	require.ErrorIs(t, c.wait(), boom)
}

func TestServerInfoKeepsResultMeta(t *testing.T) {
	out := result{"_meta": result{"example/trace": "t"}}
	newServer(t, fixtureConfig()).identify(out)
	require.Equal(t, result{
		"example/trace": "t",
		metaServerInfo:  result{"name": "indexer", "version": "test"},
	}, out["_meta"])
}
