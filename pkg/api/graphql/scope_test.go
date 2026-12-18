package graphql

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/events"
)

func scopeTestHandler(t *testing.T) *Handler {
	t.Helper()
	store := &mockStorage{latestHeight: 1, blocks: map[uint64]*types.Block{}, blocksByHash: map[common.Hash]*types.Block{}}
	parser := events.NewDynamicEventParser(events.NewEventBus(8, 8))
	h, err := NewHandlerWithOptions(store, zap.NewNop(), &HandlerOptions{
		ContractRegistrationService: events.NewContractRegistrationService(parser, nil),
	})
	require.NoError(t, err)
	return h
}

// errorCode returns the extensions.code of the first error ("" for none).
func firstErrorCode(res *graphql.Result) string {
	if len(res.Errors) == 0 {
		return ""
	}
	code, _ := res.Errors[0].Extensions["code"].(string)
	return code
}

func scopeContext(label string, scopes ...middleware.Scope) context.Context {
	return middleware.WithAPIKeyScopes(middleware.WithAPIKeyLabel(context.Background(), label), scopes)
}

const (
	registerMutation = `mutation { registerContract(input: {address: "0x1234567890123456789012345678901234567890", name: "T", abi: "[]"}) { address } }`
	unregisterMutate = `mutation { unregisterContract(address: "0x1234567890123456789012345678901234567890") }`
)

func TestContractMutationsNeedScope(t *testing.T) {
	h := scopeTestHandler(t)
	tests := []struct {
		name string
		ctx  context.Context
		code string // "" means not refused by the scope check
	}{
		{"no key", context.Background(), "UNAUTHENTICATED"},
		{"default scopes", middleware.WithAPIKeyLabel(context.Background(), "web"), "FORBIDDEN"},
		{"agent_read", scopeContext("agent", middleware.ScopeAgentRead), "FORBIDDEN"},
		{"notify_write", scopeContext("notify", middleware.ScopeNotifyWrite), "FORBIDDEN"},
		{"admin_abi", scopeContext("abi", middleware.ScopeAdminABI), ""},
	}
	for name, mutation := range map[string]string{"registerContract": registerMutation, "unregisterContract": unregisterMutate} {
		for _, tc := range tests {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				res := h.Execute(tc.ctx, mutation, nil)
				if tc.code != "" {
					require.NotEmpty(t, res.Errors)
					assert.Equal(t, tc.code, firstErrorCode(res))
					return
				}
				assert.NotContains(t, []string{"UNAUTHENTICATED", "FORBIDDEN"}, firstErrorCode(res))
			})
		}
	}
}

// Source verification stays public: no key is needed to call it.
func TestVerifyContractStaysPublic(t *testing.T) {
	h := scopeTestHandler(t)
	res := h.Execute(context.Background(), `mutation { verifyContract(address: "0x1234567890123456789012345678901234567890", sourceCode: "contract A {}", compilerVersion: "0.8.20", optimizationEnabled: false) { verified } }`, nil)
	assert.NotContains(t, []string{"UNAUTHENTICATED", "FORBIDDEN"}, firstErrorCode(res))
}
