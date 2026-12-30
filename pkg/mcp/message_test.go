package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMalformedMessages(t *testing.T) {
	cfg := fixtureConfig()
	cfg.Limits.MaxLineBytes = 4096
	c := serve(t, newServer(t, cfg))
	deep := strings.Repeat("[", 100) + strings.Repeat("]", 100)
	for _, tc := range []struct {
		line string
		code int
		id   any
	}{
		{`{`, -32700, nil},
		{`{"jsonrpc":"2.0","id":1,"method":"ping"} {}`, -32700, nil},
		{"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"\xff\"}", -32700, nil},
		{`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, -32600, nil},
		{`[]`, -32600, nil},
		{`"ping"`, -32600, nil},
		{`{"id":1,"method":"ping"}`, -32600, float64(1)},
		{`{"jsonrpc":"1.0","id":1,"method":"ping"}`, -32600, float64(1)},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, -32600, nil},
		{`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`, -32600, nil},
		{`{"jsonrpc":"2.0","id":true,"method":"ping"}`, -32600, nil},
		{`{"jsonrpc":"2.0","id":2}`, -32600, float64(2)},
		{`{"jsonrpc":"2.0","id":2,"method":3}`, -32600, float64(2)},
		{`{"jsonrpc":"2.0","id":3,"Method":"ping"}`, -32600, float64(3)},
		{`{"jsonrpc":"2.0","id":4,"method":"ping","method":"ping"}`, -32600, float64(4)},
		{`{"jsonrpc":"2.0","id":5,"method":"ping","params":[]}`, -32602, float64(5)},
		{`{"jsonrpc":"2.0","id":6,"method":"ping","params":{"a":` + deep + `}}`, -32600, float64(6)},
		{`{"jsonrpc":"2.0","id":7,"method":"ping","params":{"a":"` + strings.Repeat("x", 5000) + `"}}`, -32600, nil},
		{strings.Repeat("[", 3000), -32700, nil},
	} {
		m := c.ask(tc.line)
		require.Equal(t, tc.code, errorCode(t, m), "%.80s", tc.line)
		require.Equal(t, tc.id, m["id"], "%.80s", tc.line)
		if tc.id == nil {
			require.NotContains(t, m, "id", "%.80s", tc.line)
		}
	}
	// Nothing answers a notification, a response or an empty line.
	for _, line := range []string{
		``, `   `, `{"jsonrpc":"2.0","method":"nope"}`, `{"jsonrpc":"2.0","method":"tools/call","params":[1]}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"unknown"}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled"}`,
		`{"jsonrpc":"2.0","id":1,"result":{}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":1,"message":"x"}}`,
	} {
		c.send(line)
	}
	// The stream is still in step, and ids come back as they were written.
	c.send(`{"jsonrpc":"2.0","id":123456789012345678901234567890,"method":"ping"}` + "\r")
	select {
	case line := <-c.lines:
		require.Contains(t, line, `"id":123456789012345678901234567890`)
	case <-time.After(waitFor):
		t.Fatal("no answer")
	}
	require.NoError(t, c.end())
}

// The last line needs no newline.
func TestLastLineWithoutNewline(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))
	go func() {
		_, _ = c.in.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		_ = c.in.Close()
	}()
	require.Equal(t, float64(1), c.recv()["id"])
	require.NoError(t, c.wait())
}

func FuzzHandle(f *testing.F) {
	for _, seed := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"echo","arguments":{"text":"x"},` + modernMeta + `}}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`,
		`[[[[`, `{"a":1,"a":2}`, "\xff", `{"id":1e999999999}`,
	} {
		f.Add([]byte(seed), true)
		f.Add([]byte(seed), false)
	}
	s := newServer(f, fixtureConfig())
	f.Fuzz(func(t *testing.T, line []byte, initialized bool) {
		reply := s.Handle(context.Background(), Principal{}, ParseMessage(line), initialized)
		if reply.Data == nil {
			return
		}
		require.True(t, json.Valid(reply.Data), string(reply.Data))
		require.NotContains(t, string(reply.Data), "\n")
	})
}

func TestMessageNames(t *testing.T) {
	m := ParseMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo",` + modernMeta + `}}`))
	require.Equal(t, "echo", m.Name())
	version, named := m.ProtocolVersion()
	require.True(t, named)
	require.Equal(t, "2026-07-28", version)
	require.Equal(t, "test://doc", ParseMessage([]byte(`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"test://doc"}}`)).Name())
}

// An endless line is read through without being kept.
func TestLongLineIsNotBuffered(t *testing.T) {
	r := bufio.NewReader(io.MultiReader(
		strings.NewReader(strings.Repeat("x", 8<<20)), strings.NewReader("\nnext\n")))
	long := readLine(r, 1024)
	require.True(t, long.tooLong)
	require.Zero(t, cap(long.line))
	require.Equal(t, "next\n", string(readLine(r, 1024).line))
}

// Whatever the input, the lines read are the lines of it, in order.
func FuzzReadLine(f *testing.F) {
	f.Add([]byte("a\nbb\r\n\nccccccccccc\nd"), 4)
	f.Add([]byte("\xff\x00"), 1)
	f.Fuzz(func(t *testing.T, input []byte, limit int) {
		if limit <= 0 || limit > 1<<20 {
			return
		}
		r := bufio.NewReaderSize(bytes.NewReader(input), 16)
		for _, want := range bytes.SplitAfter(input, []byte("\n")) {
			got := readLine(r, limit)
			text := bytes.TrimSuffix(bytes.TrimSuffix(want, []byte("\n")), []byte("\r"))
			require.Equal(t, len(text) > limit, got.tooLong)
			if !got.tooLong {
				require.Equal(t, string(want), string(got.line))
			}
			if got.err != nil {
				require.ErrorIs(t, got.err, io.EOF)
				return
			}
		}
	})
}
