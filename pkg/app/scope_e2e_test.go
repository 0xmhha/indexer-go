package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// TestSecurityScopesEndToEnd runs the write and operations calls of the
// security review against the served API: without a key, or with a key that
// lacks the scope, each is refused; with the scope it is let through.
func TestSecurityScopesEndToEnd(t *testing.T) {
	const (
		keyAgent = "agent-key-0123456789abcdefab"
		keyNote  = "notify-key-0123456789abcdefa"
		keyAdmin = "admin-key-0123456789abcdefab"
	)
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.Keys = map[string]string{"agent": keyAgent, "notifier": keyNote, "admin": keyAdmin}
		cfg.API.KeyScopes = map[string][]string{"agent": {"agent_read"}, "admin": {"admin_abi", "ops_admin", "notify_write"}}
	})

	do := func(method, path, key string, body any) (int, map[string]any) {
		var rd *bytes.Reader
		if body != nil {
			data, _ := json.Marshal(body)
			rd = bytes.NewReader(data)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("X-API-Key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	rpcCode := func(out map[string]any) int {
		e, _ := out["error"].(map[string]any)
		c, _ := e["code"].(float64)
		return int(c)
	}
	gqlCode := func(out map[string]any) string {
		errs, _ := out["errors"].([]any)
		if len(errs) == 0 {
			return ""
		}
		ext, _ := errs[0].(map[string]any)["extensions"].(map[string]any)
		c, _ := ext["code"].(string)
		return c
	}
	abiCall := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "setContractABI", "params": []map[string]any{{
		"address": "0x1234567890123456789012345678901234567890", "name": "T",
		"abi": `[{"type":"event","name":"Transfer","inputs":[{"name":"from","type":"address","indexed":true}]}]`}}}
	delCall := map[string]any{"jsonrpc": "2.0", "id": 2, "method": "deleteContractABI", "params": []map[string]any{{"address": "0x1234567890123456789012345678901234567890"}}}
	createSetting := map[string]any{
		"query":     `mutation($in: CreateNotificationSettingInput!) { createNotificationSetting(input: $in) { id } }`,
		"variables": map[string]any{"in": map[string]any{"name": "s", "type": "STREAM", "eventTypes": []string{"BLOCK"}, "destination": map[string]any{}}},
	}

	// Refused: anonymous (401 from the middleware or the method), and keys
	// without the scope.
	for name, call := range map[string]map[string]any{"setContractABI": abiCall, "deleteContractABI": delCall} {
		_, out := do(http.MethodPost, "/rpc", "", call)
		assert.Equal(t, -32001, rpcCode(out), name+" anonymous")
		for _, k := range []string{keyAgent, keyNote} {
			_, out = do(http.MethodPost, "/rpc", k, call)
			assert.Equal(t, -32002, rpcCode(out), name+" without admin_abi")
		}
		_, out = do(http.MethodPost, "/rpc", keyAdmin, call)
		assert.Zero(t, rpcCode(out), name+" with admin_abi: %v", out)
	}

	_, out := do(http.MethodPost, "/graphql", "", createSetting)
	assert.Equal(t, "UNAUTHENTICATED", gqlCode(out), "notification anonymous")
	_, out = do(http.MethodPost, "/graphql", keyAgent, createSetting)
	assert.Equal(t, "FORBIDDEN", gqlCode(out), "notification with agent_read only")
	_, out = do(http.MethodPost, "/graphql", keyNote, createSetting)
	assert.NotContains(t, []string{"UNAUTHENTICATED", "FORBIDDEN"}, gqlCode(out), "default scope includes notify_write")

	for key, want := range map[string]int{"": http.StatusUnauthorized, keyAgent: http.StatusForbidden, keyNote: http.StatusForbidden, keyAdmin: http.StatusOK} {
		status, _ := do(http.MethodGet, "/subscribers", key, nil)
		assert.Equal(t, want, status, "/subscribers with key %q", strings.TrimSpace(key[:min(len(key), 5)]))
	}

	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/v1/subscriptions/stream"
	_, resp, err := gws.DefaultDialer.Dial(wsURL, http.Header{"X-API-Key": {keyAgent}})
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "stream with agent_read only")
	_, resp, err = gws.DefaultDialer.Dial(wsURL, nil)
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "stream anonymous")

	// Source verification stays public: no key, no scope refusal.
	_, out = do(http.MethodPost, "/graphql", "", map[string]any{"query": `mutation { verifyContract(address: "0x1234567890123456789012345678901234567890", sourceCode: "contract A {}", compilerVersion: "0.8.20", optimizationEnabled: false) { verified } }`})
	assert.NotContains(t, []string{"UNAUTHENTICATED", "FORBIDDEN"}, gqlCode(out), "verifyContract is public")
}
