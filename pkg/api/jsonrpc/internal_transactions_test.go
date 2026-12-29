package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// frameStore answers one page of frames, as a store in execution mode does.
type frameStore struct {
	port.QueryStore
	page port.ExecutionCallPage
	err  error
}

func (s *frameStore) ExecutionSnapshotsEnabled() bool { return true }

func (s *frameStore) ExecutionCalls(context.Context, port.ExecutionCallQuery) (port.ExecutionCallPage, error) {
	return s.page, s.err
}

func TestInternalTransactionsFromFrames(t *testing.T) {
	to := execwire.Address{2}
	store := &frameStore{page: port.ExecutionCallPage{Ref: execwire.Ref{Height: 3}, Frames: []port.ExecutionCall{
		{CallFrame: execwire.CallFrame{Type: "STATICCALL", To: &to}, Path: []uint32{0}},
		{CallFrame: execwire.CallFrame{Type: "CREATE", Value: &execwire.Word{31: 5}, Error: "out of gas"}, Path: []uint32{0, 0}, Reverted: true, AncestorReverted: true},
	}}}
	h := &Handler{storage: store, logger: zap.NewNop()}
	params := json.RawMessage(fmt.Sprintf(`{"txHash":%q}`, common.Hash{1}.Hex()))

	result, rpcErr := h.getInternalTransactions(t.Context(), params)
	require.Nil(t, rpcErr)
	rows := result.(map[string]interface{})["internals"].([]interface{})
	require.Len(t, rows, 2)
	first, second := rows[0].(map[string]interface{}), rows[1].(map[string]interface{})
	require.Contains(t, first, "value")
	require.Nil(t, first["value"])
	require.Equal(t, common.Address(to).Hex(), first["to"])
	require.Equal(t, 1, first["depth"])
	require.Equal(t, false, first["reverted"])
	require.Equal(t, "5", second["value"])
	require.Contains(t, second, "to")
	require.Nil(t, second["to"])
	require.Equal(t, 1, second["index"])
	require.Equal(t, 2, second["depth"])
	require.Equal(t, true, second["reverted"])
	require.Equal(t, true, second["ancestorReverted"])

	store.err = port.ErrExecutionConflict
	_, rpcErr = h.getInternalTransactions(t.Context(), params)
	require.NotNil(t, rpcErr)
	require.Equal(t, InternalError, rpcErr.Code)
	require.Equal(t, "internal error", rpcErr.Data)
}
