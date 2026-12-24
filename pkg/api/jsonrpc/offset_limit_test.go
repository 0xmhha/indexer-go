package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// offsetStore counts the pages getBalanceHistory reads.
type offsetStore struct {
	*mockHistoricalStorage
	reads atomic.Int32
}

func (s *offsetStore) GetBalanceHistory(_ context.Context, _ common.Address, _, _ uint64, _ port.Page) ([]port.BalanceSnapshot, string, error) {
	s.reads.Add(1)
	return nil, "", nil
}

func offsetServer(t *testing.T) (*Server, *offsetStore) {
	t.Helper()
	store := &offsetStore{mockHistoricalStorage: &mockHistoricalStorage{mockStorage: &mockStorage{}}}
	server := NewServer(store, zap.NewNop())
	server.SetMaxOffset(10000)
	t.Cleanup(server.Close)
	return server, store
}

func call(t *testing.T, s *Server, params string) *Error {
	t.Helper()
	_, rpcErr := s.HandleMethodDirect(context.Background(), "getBalanceHistory", json.RawMessage(params))
	return rpcErr
}

// TestJSONRPCOffsetOverCap: an offset above the cap is -32602 before any
// store read; the cap itself, no offset and a cursor are served.
func TestJSONRPCOffsetOverCap(t *testing.T) {
	const base = `"address": "0x456", "fromBlock": 0, "toBlock": 100, "limit": 1`
	over := []struct{ name, params string }{
		{"number", `{` + base + `, "offset": 10001}`},
		{"huge", `{` + base + `, "offset": 2000000000}`},
		{"beyond int64", `{` + base + `, "offset": 99999999999999999999}`},
		{"escaped key", `{` + base + `, "\u006fffset": 10001}`},
		// encoding/json matches struct fields without regard to case and folds
		// U+017F to s, so these reach the method's Offset field.
		{"upper case", `{` + base + `, "OFFSET": 10001}`},
		{"title case", `{` + base + `, "Offset": 10001}`},
		{"long s", `{` + base + `, "off\u017fet": 10001}`},
		{"long s raw", "{" + base + `, "offſet": 10001}`},
		{"escaped mixed case", `{` + base + `, "\u004fFFSET": 10001}`},
		// A repeated name counts with each of its values: which one a method
		// reads depends on the kind of its field.
		{"repeated, then null", `{` + base + `, "offset": 10001, "offset": null}`},
		{"repeated in another case", `{` + base + `, "offset": 10001, "OFFSET": null}`},
	}
	for _, tt := range over {
		t.Run(tt.name, func(t *testing.T) {
			s, store := offsetServer(t)
			rpcErr := call(t, s, tt.params)
			require.NotNil(t, rpcErr)
			assert.Equal(t, InvalidParams, rpcErr.Code)
			assert.Contains(t, rpcErr.Message, "after")
			data, _ := rpcErr.Data.(map[string]interface{})
			assert.Equal(t, "OFFSET_TOO_LARGE", data["code"])
			assert.EqualValues(t, 10000, data["limit"])
			assert.Zero(t, store.reads.Load(), "the store was not read")
		})
	}

	for name, params := range map[string]string{
		"at the cap": `{` + base + `, "offset": 10000}`,
		"no offset":  `{` + base + `}`,
		"cursor":     `{` + base + `, "after": "deep-cursor"}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, store := offsetServer(t)
			assert.Nil(t, call(t, s, params))
			assert.EqualValues(t, 1, store.reads.Load())
		})
	}
}

// TestJSONRPCOffsetOverCapOverHTTP: single and batch requests go through the
// same check, and one refused item does not stop the others.
func TestJSONRPCOffsetOverCapOverHTTP(t *testing.T) {
	s, store := offsetServer(t)
	body := `[` +
		`{"jsonrpc":"2.0","id":1,"method":"getBalanceHistory","params":{"address":"0x456","fromBlock":0,"toBlock":1,"offset":10001}},` +
		`{"jsonrpc":"2.0","id":2,"method":"getBalanceHistory","params":{"address":"0x456","fromBlock":0,"toBlock":1,"offset":10000}}]`
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader([]byte(body))))
	var resp []Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	require.Len(t, resp, 2)
	require.NotNil(t, resp[0].Error)
	assert.Equal(t, InvalidParams, resp[0].Error.Code)
	assert.Nil(t, resp[1].Error)
	assert.EqualValues(t, 1, store.reads.Load())
}

// TestParamsOffsetInRepeatedObjects: a struct merges the objects of a repeated
// name, so an offset counts in each of them, at any depth.
func TestParamsOffsetInRepeatedObjects(t *testing.T) {
	for _, params := range []string{
		`{"pagination": {"offset": 11}, "pagination": {}}`,
		`{"pagination": {"offset": 11}, "pagination": null}`,
		`{"a": [{"b": {"offset": 11}}], "a": [{"b": {}}]}`,
		`{"a": {}, "b": [[], {"c": 1}], "offset": 11}`, // after nested values end
	} {
		assert.NotNil(t, checkParamsOffset(json.RawMessage(params), 10), params)
	}
	for _, params := range []string{
		`{"pagination": {"offset": 10}, "pagination": {}}`,
		`{"offset": {"limit": 11}}`, `{"offset": [11]}`, `{"offset": "11"}`, `[11, "offset", 11]`,
		`{"offset": 11`, `{"offset": 11} x`, // not readable: the method's to report
	} {
		assert.Nil(t, checkParamsOffset(json.RawMessage(params), 10), params)
	}
}

// TestJSONRPCOffsetCapOff: SetMaxOffset(0) turns the check off.
func TestJSONRPCOffsetCapOff(t *testing.T) {
	s, _ := offsetServer(t)
	s.SetMaxOffset(0)
	assert.Nil(t, call(t, s, `{"address": "0x456", "fromBlock": 0, "toBlock": 100, "offset": 50000}`))
}

// TestJSONRPCOffsetOverflowIsReportedAsGiven: a number that does not fit an
// int64 is reported as the client wrote it, not as a made-up maximum.
func TestJSONRPCOffsetOverflowIsReportedAsGiven(t *testing.T) {
	s, _ := offsetServer(t)
	rpcErr := call(t, s, `{"address": "0x456", "fromBlock": 0, "toBlock": 100, "offset": 99999999999999999999}`)
	require.NotNil(t, rpcErr)
	assert.Contains(t, rpcErr.Message, "99999999999999999999")
	assert.NotContains(t, rpcErr.Message, "9223372036854775807")
	data := rpcErr.Data.(map[string]interface{})
	assert.Equal(t, "99999999999999999999", data["offset"])
}
