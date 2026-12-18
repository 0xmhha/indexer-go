package jsonrpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
)

// keyContext returns a context as the middleware builds it for a key with
// the given scopes.
func keyContext(label string, scopes ...middleware.Scope) context.Context {
	ctx := middleware.WithAPIKeyLabel(context.Background(), label)
	return middleware.WithAPIKeyScopes(ctx, scopes)
}

const scopeTestABI = `[{"type":"event","name":"Transfer","inputs":[{"name":"from","type":"address","indexed":true}]}]`

func TestABIMethodsNeedAdminABIScope(t *testing.T) {
	store := &mockStorage{latestHeight: 1, blocks: map[uint64]*types.Block{}, blocksByHash: map[common.Hash]*types.Block{}}
	server := NewServer(store, zap.NewNop())
	t.Cleanup(server.Close)

	setParams, _ := json.Marshal([]map[string]any{{"address": "0x1234567890123456789012345678901234567890", "name": "T", "abi": scopeTestABI}})
	delParams, _ := json.Marshal([]map[string]any{{"address": "0x1234567890123456789012345678901234567890"}})
	calls := map[string]json.RawMessage{"setContractABI": setParams, "deleteContractABI": delParams}

	tests := []struct {
		name     string
		ctx      context.Context
		wantCode int // 0: success
	}{
		{"no key", context.Background(), Unauthorized},
		{"key without scopes entry (default notify_write)", middleware.WithAPIKeyLabel(context.Background(), "web"), Forbidden},
		{"agent_read key", keyContext("agent", middleware.ScopeAgentRead), Forbidden},
		{"empty scopes", keyContext("none"), Forbidden},
		{"admin_verify key", keyContext("ver", middleware.ScopeAdminVerify), Forbidden},
		{"admin_abi key", keyContext("abi", middleware.ScopeAdminABI), 0},
	}
	for method, params := range calls {
		for _, tc := range tests {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				_, err := server.HandleMethodDirect(tc.ctx, method, params)
				if tc.wantCode == 0 {
					assert.Nil(t, err)
					return
				}
				require.NotNil(t, err)
				assert.Equal(t, tc.wantCode, err.Code)
			})
		}
	}
}

func TestNotificationMethodsNeedNotifyWriteScope(t *testing.T) {
	store := &mockStorage{latestHeight: 1, blocks: map[uint64]*types.Block{}, blocksByHash: map[common.Hash]*types.Block{}}
	server := NewServer(store, zap.NewNop())
	t.Cleanup(server.Close)
	_, err := server.HandleMethodDirect(keyContext("agent", middleware.ScopeAgentRead), "notification_getSettings", json.RawMessage(`{}`))
	require.NotNil(t, err)
	assert.Equal(t, Forbidden, err.Code)
	_, err = server.HandleMethodDirect(context.Background(), "notification_getSettings", json.RawMessage(`{}`))
	require.NotNil(t, err)
	assert.Equal(t, Unauthorized, err.Code)
}
