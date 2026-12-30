package jsonrpc

import (
	"context"
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// executionStore answers as a store in execution mode whose reads fail with
// err.
type executionStore struct {
	*storage.PebbleStorage
	err error
}

func (executionStore) ExecutionSnapshotsEnabled() bool { return true }
func (s executionStore) ExecutionCalls(context.Context, port.ExecutionCallQuery) (port.ExecutionCallPage, error) {
	return port.ExecutionCallPage{}, s.err
}
func (s executionStore) ExecutionCallRange(context.Context, port.ExecutionCallRangeQuery) (port.ExecutionCallRangePage, error) {
	return port.ExecutionCallRangePage{}, s.err
}
func (s executionStore) VisibleExecutionAccount(context.Context, execwire.Address) (port.ExecutionAccountView, error) {
	return port.ExecutionAccountView{}, s.err
}
func (s executionStore) VisibleExecutionStorage(context.Context, execwire.Address, execwire.Word) (port.ExecutionStorageView, error) {
	return port.ExecutionStorageView{}, s.err
}
func (s executionStore) VisibleExecutionCode(context.Context, execwire.Address) (port.ExecutionCodeView, error) {
	return port.ExecutionCodeView{}, s.err
}
func (s executionStore) GetBalanceHistory(context.Context, common.Address, uint64, uint64, port.Page) ([]port.BalanceSnapshot, string, error) {
	return nil, "", s.err
}
func (s executionStore) ExecutionStatus(context.Context) (port.ExecutionControl, error) {
	return port.ExecutionControl{ExecutionConfig: port.ExecutionConfig{Anchor: execwire.Ref{Height: 3}}}, nil
}

// The methods that answer from execution data, with params they take.
func executionCallsOfV2() map[string]string {
	addr := dataAddress.Hex()
	return map[string]string{
		"idx_listInternalTransactions": fmt.Sprintf(`{"txHash":%q}`, common.Hash{0xaa}.Hex()),
		"idx_listExecutionCalls":       fmt.Sprintf(`{"address":%q,"fromBlock":"0x1","toBlock":"0x2"}`, addr),
		"idx_getExecutionAccount":      fmt.Sprintf(`{"address":%q}`, addr),
		"idx_getExecutionStorage":      fmt.Sprintf(`{"address":%q,"slot":%q}`, addr, common.Hash{1}.Hex()),
		"idx_getExecutionCode":         fmt.Sprintf(`{"address":%q}`, addr),
	}
}

func TestIdxOutsideExecutionMode(t *testing.T) {
	s := idxServer(t, dataStore(t))
	for method, params := range executionCallsOfV2() {
		_, rpcErr := idxCall(t, s, method, params)
		if !assert.NotNil(t, rpcErr, method) {
			continue
		}
		// The lists of calls name the calls; a state read names the state.
		if method == "idx_listInternalTransactions" || method == "idx_listExecutionCalls" {
			assert.Equal(t, ExecutionCallsNotCollected, rpcErr.Code, method)
			assert.Equal(t, "execution_calls_not_collected", rpcErr.Message, method)
			assert.Equal(t, map[string]interface{}{"code": "execution_calls_not_collected"}, rpcErr.Data, method)
			continue
		}
		assert.Equal(t, IndexIncomplete, rpcErr.Code, method)
		assert.Equal(t, map[string]interface{}{"feature": "execution.state"}, rpcErr.Data, method)
	}
	// An unknown transaction is null whatever the store collects.
	assert.Equal(t, "null", idxResult(t, s, "idx_listInternalTransactions",
		fmt.Sprintf(`{"txHash":%q}`, common.Hash{0xbb}.Hex())))
}

func TestIdxExecutionReadFailures(t *testing.T) {
	balanceParams := fmt.Sprintf(`{"address":%q}`, dataAddress.Hex())
	state := []string{"idx_getExecutionAccount", "idx_getExecutionStorage", "idx_getExecutionCode", "idx_listBalanceHistory"}
	params := executionCallsOfV2()
	params["idx_listBalanceHistory"] = balanceParams
	for _, tc := range []struct {
		err     error
		methods []string
		code    int
	}{
		{port.ErrExecutionCoverage, state, IndexIncomplete},
		{port.ErrExecutionRewinding, state, SnapshotUnavailable},
		{port.ErrExecutionMaintenance, state, SnapshotUnavailable},
		{port.ErrExecutionUninitialized, state, SnapshotUnavailable},
		{port.ErrExecutionConflict, state, InternalError},
		{port.ErrNotFound, []string{"idx_listInternalTransactions"}, ExecutionCallsNotCollected},
		{port.ErrExecutionStale, []string{"idx_listInternalTransactions", "idx_listExecutionCalls"}, ExecutionCallCursorStale},
		{port.ErrExecutionRewinding, []string{"idx_listInternalTransactions", "idx_listExecutionCalls"}, SnapshotUnavailable},
		{port.ErrExecutionCoverage, []string{"idx_listExecutionCalls"}, ExecutionCallsNotCollected},
		{port.ErrExecutionConflict, []string{"idx_listInternalTransactions"}, InternalError},
		{port.ErrExecutionConflict, []string{"idx_listExecutionCalls"}, SnapshotUnavailable},
	} {
		s := idxServer(t, executionStore{dataStore(t), tc.err})
		for _, method := range tc.methods {
			_, rpcErr := idxCall(t, s, method, params[method])
			if !assert.NotNil(t, rpcErr, "%s %v", method, tc.err) {
				continue
			}
			assert.Equal(t, tc.code, rpcErr.Code, "%s %v", method, tc.err)
			if tc.code == IndexIncomplete {
				assert.Equal(t, map[string]interface{}{"feature": "execution.state"}, rpcErr.Data, method)
			}
		}
	}
	// Below the first covered block there is nothing to read.
	s := idxServer(t, executionStore{dataStore(t), nil})
	_, rpcErr := idxCall(t, s, "idx_listBalanceHistory", fmt.Sprintf(`{"address":%q,"toBlock":"0x2"}`, dataAddress.Hex()))
	require.NotNil(t, rpcErr)
	assert.Equal(t, IndexIncomplete, rpcErr.Code)
}

func TestIdxExecutionRefusals(t *testing.T) {
	s := idxServer(t, executionStore{dataStore(t), nil})
	addr := fmt.Sprintf(`"address":%q`, dataAddress.Hex())
	hash := common.Hash{0xaa}
	tx := fmt.Sprintf(`"txHash":%q`, hash.Hex())
	// A cursor of the right length for another transaction.
	other := base64.RawURLEncoding.EncodeToString(make([]byte, 76))
	for _, tc := range []struct{ method, params string }{
		{"idx_listInternalTransactions", `{}`},
		{"idx_listInternalTransactions", `{"txHash":"0x1"}`},
		{"idx_listInternalTransactions", `{` + tx + `,"limit":101}`},
		{"idx_listInternalTransactions", `{` + tx + `,"after":""}`},
		{"idx_listInternalTransactions", `{` + tx + `,"after":"!"}`},
		{"idx_listInternalTransactions", `{` + tx + `,"after":"YWJj"}`},
		{"idx_listInternalTransactions", `{` + tx + `,"after":"` + other + `"}`},
		{"idx_listExecutionCalls", `{}`},
		{"idx_listExecutionCalls", `{` + addr + `,"fromBlock":"0x1"}`},
		{"idx_listExecutionCalls", `{` + addr + `,"toBlock":"0x1"}`},
		{"idx_listExecutionCalls", `{` + addr + `,"fromBlock":"0x2","toBlock":"0x1"}`},
		{"idx_listExecutionCalls", `{` + addr + `,"fromBlock":"0x1","toBlock":"0x81"}`},
		{"idx_listExecutionCalls", `{` + addr + `,"fromBlock":"0x8000000000000000","toBlock":"0x8000000000000000"}`},
		{"idx_listExecutionCalls", `{` + addr + `,"fromBlock":"0x1","toBlock":"0x1","limit":101}`},
		{"idx_listExecutionCalls", `{` + addr + `,"fromBlock":"0x1","toBlock":"0x1","cursor":"a"}`},
		{"idx_getExecutionAccount", `{}`},
		{"idx_getExecutionStorage", `{` + addr + `}`},
		{"idx_getExecutionStorage", `{` + addr + `,"slot":"0x01"}`},
		{"idx_getExecutionCode", `{"address":"0x12"}`},
	} {
		_, rpcErr := idxCall(t, s, tc.method, tc.params)
		if assert.NotNil(t, rpcErr, "%s %s", tc.method, tc.params) {
			assert.Equal(t, InvalidParams, rpcErr.Code, "%s %s: %s", tc.method, tc.params, rpcErr.Message)
		}
	}
	// The store refuses a cursor it did not write.
	s = idxServer(t, executionStore{dataStore(t), port.ErrInvalidData})
	_, rpcErr := idxCall(t, s, "idx_listExecutionCalls", `{`+addr+`,"fromBlock":"0x1","toBlock":"0x1","after":"abc"}`)
	require.NotNil(t, rpcErr)
	assert.Equal(t, InvalidParams, rpcErr.Code)
	assert.Equal(t, badCursor, rpcErr.Data)
}
