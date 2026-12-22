package jsonrpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// rewindingHandler returns a handler whose store refuses every query
// snapshot, and the probe that counts the attempts.
func rewindingHandler(t *testing.T) (*Handler, *executionSnapshotProbe) {
	t.Helper()
	probe := &executionSnapshotProbe{mockStorage: &mockStorage{}, fail: port.ErrExecutionRewinding}
	h := NewHandler(probe, zap.NewNop())
	t.Cleanup(h.Close)
	return h, probe
}

func TestMethodsWithoutSnapshot(t *testing.T) {
	h, probe := rewindingHandler(t)
	ctx := keyContext("op", middleware.ScopeNotifyWrite, middleware.ScopeAdminABI)
	methods := append([]string{"setContractABI", "deleteContractABI"}, GetNotificationMethods()...)
	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			_, err := h.HandleMethod(ctx, method, json.RawMessage(`[]`))
			require.NotNil(t, err)
			assert.NotEqual(t, -32050, err.Code, err.Message)
			assert.Zero(t, probe.calls)
		})
	}
}

func TestQueryMethodsOpenASnapshot(t *testing.T) {
	for _, method := range []string{"getBlock", "getContractABI", "listContractABIs", "decodeLog", "eth_newBlockFilter", "eth_uninstallFilter"} {
		t.Run(method, func(t *testing.T) {
			h, probe := rewindingHandler(t)
			_, err := h.HandleMethod(context.Background(), method, nil)
			require.NotNil(t, err)
			assert.Equal(t, -32050, err.Code)
			assert.Equal(t, 1, probe.calls)
		})
	}
}

func TestScopeErrors(t *testing.T) {
	reader := keyContext("agent", middleware.ScopeAgentRead)
	const (
		noKeyNotify = `{"code":-32001,"message":"notification methods need an API key (api.keys; X-API-Key header)"}`
		noNotify    = `{"code":-32002,"message":"notification methods need the notify_write scope (api.key_scopes)"}`
	)
	tests := []struct {
		method string
		ctx    context.Context
		want   string
	}{
		{"notification_getSettings", context.Background(), noKeyNotify},
		{"notification_getSettings", reader, noNotify},
		{"notification_createSetting", context.Background(), noKeyNotify},
		// The prefix alone asks for the scope, served or not.
		{"notification_nothing", context.Background(), noKeyNotify},
		{"notification_nothing", reader, noNotify},
		{"setContractABI", context.Background(), `{"code":-32001,"message":"setContractABI need an API key (api.keys; X-API-Key header)"}`},
		{"deleteContractABI", reader, `{"code":-32002,"message":"deleteContractABI need the admin_abi scope (api.key_scopes)"}`},
	}
	for _, tc := range tests {
		t.Run(tc.method, func(t *testing.T) {
			h, probe := rewindingHandler(t)
			result, err := h.HandleMethod(tc.ctx, tc.method, json.RawMessage(`{}`))
			require.Nil(t, result)
			require.NotNil(t, err)
			got, marshalErr := json.Marshal(err)
			require.NoError(t, marshalErr)
			assert.Equal(t, tc.want, string(got))
			assert.Zero(t, probe.calls)
		})
	}
}

func TestOffsetIsCheckedBeforeLookupAndScope(t *testing.T) {
	h, probe := rewindingHandler(t)
	for _, method := range []string{"nothing", "notification_list", "setContractABI", "getBlock"} {
		_, err := h.HandleMethod(context.Background(), method, json.RawMessage(`{"offset":1000000000}`))
		require.NotNil(t, err, method)
		assert.Equal(t, InvalidParams, err.Code, method)
	}
	assert.Zero(t, probe.calls)
}
