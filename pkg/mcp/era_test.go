package mcp

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestModernSequence(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))

	d := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+modernMeta+`}}`))
	require.Equal(t, "complete", d["resultType"])
	require.Equal(t, []any{"2026-07-28"}, d["supportedVersions"])
	require.Contains(t, d["capabilities"], "tools")
	require.Contains(t, []any{"public", "private"}, d["cacheScope"])
	require.Contains(t, d, "ttlMs")
	require.Equal(t, map[string]any{"name": "indexer", "version": "test"},
		d["_meta"].(map[string]any)["io.modelcontextprotocol/serverInfo"])

	for i, method := range []string{"tools/list", "resources/list", "resources/templates/list", "prompts/list"} {
		r := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":"l`+string(rune('a'+i))+`","method":"`+method+`","params":{`+modernMeta+`}}`))
		require.Equal(t, "complete", r["resultType"], method)
		require.Equal(t, "private", r["cacheScope"], method)
		require.Equal(t, float64(0), r["ttlMs"], method)
		require.NotContains(t, r, "nextCursor", method)
	}

	tools := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+modernMeta+`}}`))["tools"].([]any)
	require.Len(t, tools, 1)
	tool := tools[0].(map[string]any)
	require.Equal(t, "echo", tool["name"])
	require.Equal(t, "object", tool["inputSchema"].(map[string]any)["type"])
	require.Equal(t, map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
		tool["annotations"])

	call := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"<a&b>"},`+modernMeta+`}}`))
	require.Equal(t, "complete", call["resultType"])
	require.NotContains(t, call, "isError")
	require.NotContains(t, call, "ttlMs")
	structured := call["structuredContent"].(map[string]any)
	require.Equal(t, "local", structured["label"])
	content := call["content"].([]any)[0].(map[string]any)
	require.Equal(t, "text", content["type"])
	require.JSONEq(t, `{"arguments":{"text":"<a&b>"},"label":"local"}`, content["text"].(string))

	read := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"test://doc",`+modernMeta+`}}`))
	require.Equal(t, "private", read["cacheScope"])
	require.Equal(t, []any{map[string]any{"uri": "test://doc", "mimeType": "text/plain", "text": "hello"}}, read["contents"])
	read = resultOf(t, c.ask(`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"test://item/7/abi",`+modernMeta+`}}`))
	require.Equal(t, "7", read["contents"].([]any)[0].(map[string]any)["text"])

	got := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"explain","arguments":{"tx":"0x1"},`+modernMeta+`}}`))
	require.Equal(t, []any{map[string]any{"role": "user", "content": map[string]any{"type": "text", "text": "explain 0x1"}}}, got["messages"])
	require.Equal(t, "complete", got["resultType"])

	require.NoError(t, c.end())
}

func TestLegacySequence(t *testing.T) {
	for asked, answered := range map[string]string{
		"2025-11-25": "2025-11-25", "2025-06-18": "2025-06-18",
		"2024-11-05": "2025-11-25", "2026-07-28": "2025-11-25",
	} {
		c := serve(t, newServer(t, fixtureConfig()))
		init := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+asked+
			`","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
		require.Equal(t, answered, init["protocolVersion"], asked)
		require.Equal(t, map[string]any{"name": "indexer", "version": "test"}, init["serverInfo"])
		require.Contains(t, init["capabilities"], "resources")
		require.NotContains(t, init, "resultType")
		c.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		require.Empty(t, resultOf(t, c.ask(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)))

		for _, method := range []string{"tools/list", "resources/list", "resources/templates/list", "prompts/list"} {
			r := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":3,"method":"`+method+`"}`))
			for _, key := range []string{"resultType", "ttlMs", "cacheScope"} {
				require.NotContains(t, r, key, method)
			}
		}
		call := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","_meta":{"progressToken":1}}}`))
		require.NotContains(t, call, "resultType")
		require.Contains(t, call, "structuredContent")
		read := resultOf(t, c.ask(`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"test://doc"}}`))
		require.NotContains(t, read, "ttlMs")
		require.Equal(t, -32002, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":6,"method":"resources/read","params":{"uri":"test://none"}}`)))
		require.Equal(t, -32002, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":7,"method":"resources/read","params":{"uri":"test://item/gone/abi"}}`)))
		resultOf(t, c.ask(`{"jsonrpc":"2.0","id":8,"method":"prompts/get","params":{"name":"explain","arguments":{"tx":"0x1"}}}`))
		require.Equal(t, -32601, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":9,"method":"server/discover"}`)))
		require.NoError(t, c.end())
	}
}

// A call needs either the handshake of the earlier revisions or the version in
// the request; both eras can follow each other on one process.
func TestEraSelection(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))
	const bare = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`
	require.Equal(t, -32602, errorCode(t, c.ask(bare)))
	require.Equal(t, -32602, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)))
	require.Empty(t, resultOf(t, c.ask(`{"jsonrpc":"2.0","id":3,"method":"ping"}`)))

	resultOf(t, c.ask(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo",`+modernMeta+`}}`))
	// The request of the current revision opens nothing for bare ones.
	require.Equal(t, -32602, errorCode(t, c.ask(bare)))
	require.Equal(t, -32601, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":5,"method":"ping","params":{`+modernMeta+`}}`)))
	require.Equal(t, -32601, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":6,"method":"initialize","params":{`+modernMeta+`}}`)))

	// A refused initialize is no handshake.
	require.Equal(t, -32602, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":7,"method":"initialize","params":{}}`)))
	require.Equal(t, -32602, errorCode(t, c.ask(bare)))
	resultOf(t, c.ask(`{"jsonrpc":"2.0","id":8,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`))
	require.NotContains(t, resultOf(t, c.ask(bare)), "resultType")
	require.Equal(t, "complete",
		resultOf(t, c.ask(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"echo",`+modernMeta+`}}`))["resultType"])
	require.NoError(t, c.end())
}

func TestModernEnvelopeErrors(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))
	for _, tc := range []struct {
		meta string
		code int
	}{
		{`{}`, -32602},
		{`{"io.modelcontextprotocol/protocolVersion":1,"io.modelcontextprotocol/clientCapabilities":{}}`, -32602},
		{`{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`, -32602},
		{`{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":[]}`, -32602},
		{`{"io.modelcontextprotocol/protocolVersion":"2030-01-01","io.modelcontextprotocol/clientCapabilities":{}}`, -32022},
		{`{"io.modelcontextprotocol/protocolVersion":"2025-11-25","io.modelcontextprotocol/clientCapabilities":{}}`, -32022},
	} {
		m := c.ask(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":` + tc.meta + `}}`)
		require.Equal(t, tc.code, errorCode(t, m), tc.meta)
		if tc.code == -32022 {
			data := m["error"].(map[string]any)["data"].(map[string]any)
			require.Equal(t, []any{"2026-07-28"}, data["supported"])
			require.NotEmpty(t, data["requested"])
		}
	}
	require.Equal(t, -32602, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"test://none",`+modernMeta+`}}`)))
	require.Equal(t, -32601, errorCode(t, c.ask(`{"jsonrpc":"2.0","id":3,"method":"logging/setLevel","params":{`+modernMeta+`}}`)))
	require.NoError(t, c.end())
}

func TestRequestErrors(t *testing.T) {
	c := serve(t, newServer(t, fixtureConfig()))
	for params, method := range map[string]string{
		`"name":"nope"`:                         "tools/call",
		`"arguments":{}`:                        "tools/call",
		`"name":1`:                              "tools/call",
		`"cursor":"x"`:                          "tools/list",
		`"cursor":""`:                           "prompts/list",
		`"uri":7`:                               "resources/read",
		`"name":"none"`:                         "prompts/get",
		`"name":"explain"`:                      "prompts/get",
		`"name":"explain","arguments":{"tx":1}`: "prompts/get",
		`"name":"explain","arguments":{"tx":"1","x":"2"}`: "prompts/get",
		`"name":"explain","arguments":["1"]`:              "prompts/get",
	} {
		m := c.ask(`{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + params + `,` + modernMeta + `}}`)
		require.Equal(t, -32602, errorCode(t, m), params)
	}
	require.NoError(t, c.end())
}
