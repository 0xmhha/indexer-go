package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const (
	heightResult = `{"jsonrpc":"2.0","result":{"height":7},"id":`
	heightCall   = `{"jsonrpc":"2.0","method":"getLatestHeight","params":{},"id":`
	heightNotify = `{"jsonrpc":"2.0","method":"getLatestHeight","params":{}}`
)

func newConformanceServer(t *testing.T) (*Server, *countingStore) {
	t.Helper()
	store := &countingStore{mockStorage: &mockStorage{latestHeight: 7}}
	server := NewServer(store, zap.NewNop())
	t.Cleanup(server.Close)
	store.reads.Store(0)
	return server, store
}

func post(server http.Handler, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/rpc", strings.NewReader(body)))
	return w
}

// The answer repeats the client's id, except that HTML characters are escaped
// as everywhere in the answer. Ids of a type JSON-RPC 2.0 forbids are decoded
// and encoded again.
func TestResponseID(t *testing.T) {
	tests := []struct {
		name, id, want string
	}{
		{"null", `null`, `null`},
		{"integer", `1`, `1`},
		{"negative zero", `-0`, `-0`},
		{"over 2^53", `9007199254740993`, `9007199254740993`},
		{"over int64", `123456789012345678901234567890`, `123456789012345678901234567890`},
		{"fraction", `1.0`, `1.0`},
		{"exponent", `1e3`, `1e3`},
		{"over float64", `1e400`, `1e400`},
		{"string", `"abc"`, `"abc"`},
		{"empty string", `""`, `""`},
		{"non-ASCII", `"블록-é"`, `"블록-é"`},
		{"unicode escape", `"\u00e9"`, `"\u00e9"`},
		{"solidus escape", `"a\/b"`, `"a\/b"`},
		{"lone surrogate", `"\ud800"`, `"\ud800"`},
		{"HTML characters", `"<a&b>"`, `"\u003ca\u0026b\u003e"`},
		{"line separator", "\"\u2028\"", `"\u2028"`},
		{"invalid UTF-8", "\"a\xffb\"", "\"a\ufffdb\""},
		{"object", `{"b": 1.0, "a": 9007199254740993}`, `{"a":9007199254740992,"b":1}`},
		{"array", `[1.0, "x"]`, `[1,"x"]`},
		{"object with a number over float64", `{"b": 1e400}`, `{"b":1e400}`},
		{"boolean", `true`, `true`},
	}
	server, _ := newConformanceServer(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := heightResult + tt.want + "}\n"
			assert.Equal(t, want, post(server, heightCall+tt.id+`}`).Body.String())
			assert.Equal(t, "["+strings.TrimSuffix(want, "\n")+"]\n",
				post(server, "["+heightCall+tt.id+`}]`).Body.String())
		})
	}

	t.Run("error answer", func(t *testing.T) {
		got := post(server, `{"jsonrpc":"1.0","id": 9007199254740993 }`).Body.String()
		assert.Contains(t, got, `"id":9007199254740993}`)
	})
}

// The existing paths answer a request without an id, with "id": null.
func TestNotificationAnsweredByDefault(t *testing.T) {
	server, _ := newConformanceServer(t)
	answer := heightResult + `null}`

	w := post(server, heightNotify)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, answer+"\n", w.Body.String())

	w = post(server, "["+heightNotify+","+heightCall+"2}]")
	assert.Equal(t, "["+answer+","+heightResult+"2}]\n", w.Body.String())
}

func TestSilentNotifications(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
		want       string // "" means an empty body
		reads      int32
	}{
		{"single", heightNotify, http.StatusNoContent, "", 1},
		{"unknown method", `{"jsonrpc":"2.0","method":"nope"}`, http.StatusNoContent, "", 0},
		{"batch of notifications", "[" + heightNotify + "," + heightNotify + "]", http.StatusNoContent, "", 2},
		{"mixed batch", "[" + heightNotify + "," + heightCall + "2}," + heightNotify + "]", http.StatusOK, "[" + heightResult + "2}]\n", 3},
		{"null id is a call", heightCall + `null}`, http.StatusOK, heightResult + "null}\n", 1},
		// An invalid request object is not a notification.
		{"wrong version", `{"method":"getLatestHeight"}`, http.StatusOK,
			`{"jsonrpc":"2.0","error":{"code":-32600,"message":"invalid jsonrpc version"},"id":null}` + "\n", 0},
		{"no method", `[{"jsonrpc":"2.0"}]`, http.StatusOK,
			`[{"jsonrpc":"2.0","error":{"code":-32600,"message":"missing method"},"id":null}]` + "\n", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, store := newConformanceServer(t)
			server.silentNotifications = true
			w := post(server, tt.body)
			assert.Equal(t, tt.status, w.Code)
			assert.Equal(t, tt.want, w.Body.String())
			assert.Equal(t, tt.reads, store.reads.Load(), "methods run")
		})
	}
}

// One failing item of a batch leaves the others alone, and the answers keep
// the order of the requests.
func TestBatchErrorIsolation(t *testing.T) {
	items := []struct {
		body string
		code int // 0: success
	}{
		{heightCall + `"a"}`, 0},
		{`{"jsonrpc":"2.0","id":"b","method":"nope"}`, MethodNotFound},
		{`{"jsonrpc":"2.0","id":"c","method":"getBlock","params":[1]}`, InvalidParams},
		{`{"jsonrpc":"2.0","id":"d","method":"getBlock"}`, InvalidParams},
		{`{"jsonrpc":"2.0","id":"e","method":"eth_getFilterChanges","params":{}}`, InvalidParams},
		{`{"jsonrpc":"1.0","id":"f","method":"getLatestHeight"}`, InvalidRequest},
		{`null`, InvalidRequest},
		{heightCall + `"h"}`, 0},
	}
	server, store := newConformanceServer(t)
	bodies := make([]string, len(items))
	for i, item := range items {
		bodies[i] = item.body
	}

	var answers []struct {
		ID    *string `json:"id"`
		Error *Error  `json:"error"`
	}
	w := post(server, "["+strings.Join(bodies, ",")+"]")
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answers))
	require.Len(t, answers, len(items))
	for i, item := range items {
		var req Request
		require.NoError(t, json.Unmarshal([]byte(item.body), &req))
		if req.ID != nil {
			require.NotNil(t, answers[i].ID, "item %d", i)
			assert.Equal(t, string(req.ID), `"`+*answers[i].ID+`"`, "item %d", i)
		}
		if item.code == 0 {
			assert.Nil(t, answers[i].Error, "item %d", i)
			continue
		}
		require.NotNil(t, answers[i].Error, "item %d", i)
		assert.Equal(t, item.code, answers[i].Error.Code, "item %d", i)
	}
	assert.Equal(t, int32(2), store.reads.Load())
}

// The built-in methods that succeed with no value.
var nilResultCalls = []struct{ method, params string }{
	{"getContractCreation", `{"address":"0x01"}`},
	{"getERC20Transfer", `{"txHash":"0x01"}`},
	{"getERC721Transfer", `{"txHash":"0x01"}`},
	{"getERC721Owner", `{"token":"0x01","tokenId":"1"}`},
	{"getSetCodeAuthorization", `{"txHash":"0x01","authIndex":0}`},
}

func TestNilResult(t *testing.T) {
	server := NewServer(&mockAddressIndexStorage{mockStorage: &mockStorage{latestHeight: 7}}, zap.NewNop())
	t.Cleanup(server.Close)

	for _, call := range nilResultCalls {
		t.Run(call.method, func(t *testing.T) {
			result, rpcErr := server.HandleMethodDirect(context.Background(), call.method, json.RawMessage(call.params))
			require.Nil(t, rpcErr)
			require.Nil(t, result)

			body := `{"jsonrpc":"2.0","id":1,"method":"` + call.method + `","params":` + call.params + `}`
			// The existing paths leave the member out.
			assert.Equal(t, `{"jsonrpc":"2.0","id":1}`+"\n", post(server, body).Body.String())
			server.explicitNullResult = true
			defer func() { server.explicitNullResult = false }()
			assert.Equal(t, `{"jsonrpc":"2.0","result":null,"id":1}`+"\n", post(server, body).Body.String())
			assert.Equal(t, `[{"jsonrpc":"2.0","result":null,"id":1}]`+"\n", post(server, "["+body+"]").Body.String())
		})
	}

	// An error answer never carries a result.
	got := post(server, `{"jsonrpc":"2.0","id":1,"method":"nope"}`).Body.String()
	assert.NotContains(t, got, `"result"`)
}

// What a go-ethereum client makes of the two shapes of an empty success.
func TestGethClientEmptySuccess(t *testing.T) {
	server := NewServer(&mockAddressIndexStorage{mockStorage: &mockStorage{latestHeight: 7}}, zap.NewNop())
	t.Cleanup(server.Close)
	hs := httptest.NewServer(server)
	t.Cleanup(hs.Close)

	type params struct {
		Address string `json:"address"`
	}
	type creation struct{ Creator string }

	// The client only sends positional params, which these methods refuse.
	plain, err := gethrpc.Dial(hs.URL)
	require.NoError(t, err)
	t.Cleanup(plain.Close)
	var rpcErr gethrpc.Error
	require.ErrorAs(t, plain.Call(nil, "getContractCreation", params{Address: "0x01"}), &rpcErr)
	assert.Equal(t, InvalidParams, rpcErr.ErrorCode())

	// So unwrap the single argument on the way out.
	client, err := gethrpc.DialOptions(context.Background(), hs.URL,
		gethrpc.WithHTTPClient(&http.Client{Transport: unwrapParams{}}))
	require.NoError(t, err)
	t.Cleanup(client.Close)

	call := func(result any) error {
		return client.Call(result, "getContractCreation", params{Address: "0x01"})
	}

	for _, explicit := range []bool{false, true} {
		server.explicitNullResult = explicit
		pointer := &creation{Creator: "old"}
		raw := json.RawMessage("old")
		value := creation{Creator: "old"}
		errs := []error{call(&pointer), call(&raw), call(&value), call(nil)}
		batch := []gethrpc.BatchElem{{Method: "getContractCreation", Args: []any{params{Address: "0x01"}}, Result: &raw}}
		if !explicit {
			for _, err := range errs {
				assert.ErrorIs(t, err, gethrpc.ErrNoResult)
			}
			assert.NotNil(t, pointer, "left as it was")
			require.NoError(t, client.BatchCall(batch))
			assert.ErrorIs(t, batch[0].Error, gethrpc.ErrNoResult)
			continue
		}
		for _, err := range errs {
			assert.NoError(t, err)
		}
		assert.Nil(t, pointer)
		assert.Equal(t, "null", string(raw))
		assert.Equal(t, "old", value.Creator, "null leaves a value as it was")
		require.NoError(t, client.BatchCall(batch))
		assert.NoError(t, batch[0].Error)
	}
}

// unwrapParams sends "params": [x] as "params": x, in a request or a batch.
type unwrapParams struct{}

func (unwrapParams) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	body = []byte(strings.NewReplacer(`"params":[{`, `"params":{`, `}]}`, `}}`).Replace(string(body)))
	out := r.Clone(r.Context())
	out.Body = io.NopCloser(bytes.NewReader(body))
	out.ContentLength = int64(len(body))
	return http.DefaultTransport.RoundTrip(out)
}
