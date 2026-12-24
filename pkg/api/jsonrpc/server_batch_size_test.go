package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// bigAnswers registers a method that answers the number of bytes it is asked
// for and returns a server with it, and how often it ran.
func bigAnswers(t *testing.T) (*Server, *atomic.Int32) {
	t.Helper()
	restoreRegistry(t)
	ran := new(atomic.Int32)
	RegisterSpec(Spec{Name: "test_big", Protocols: bothProtocols,
		Handler: func(_ context.Context, _ MethodDeps, params json.RawMessage) (interface{}, *Error) {
			ran.Add(1)
			var size []int
			if err := json.Unmarshal(params, &size); err != nil {
				return nil, invalidParams("size")
			}
			return strings.Repeat("a", size[0]), nil
		}})
	s := NewServer(&mockStorage{latestHeight: 7}, zap.NewNop())
	t.Cleanup(s.Close)
	return s, ran
}

func bigCall(id, size int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"test_big","params":[%d]}`, id, size)
}

func TestBatchResponseSizeIsBounded(t *testing.T) {
	const part = 12 << 20
	s, ran := bigAnswers(t)
	for name, h := range map[string]http.Handler{"v1": s, "v2": s.V2()} {
		t.Run(name, func(t *testing.T) {
			ran.Store(0)
			count := func(method string) float64 {
				return testutil.ToFloat64(calls.WithLabelValues(name, method))
			}
			before, unknown := count("test_big"), count(unknownMethod)
			body := list(bigCall(1, part), bigCall(2, part), bigCall(3, part), bigCall(4, 1),
				`{"jsonrpc":"1.0","id":"five","method":"test_big"}`)
			w := post(h, body)
			require.Equal(t, http.StatusOK, w.Code)
			assert.EqualValues(t, 3, ran.Load(), "nothing runs after the bound is passed")
			assert.Equal(t, 4.0, count("test_big")+count(unknownMethod)-before-unknown-1, "refused calls are counted")

			var out []struct {
				Result *string
				Error  *Error
				ID     json.RawMessage
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
			require.Len(t, out, 5)
			for i := range 2 {
				require.NotNil(t, out[i].Result, i)
				assert.Len(t, *out[i].Result, part)
			}
			for i, id := range []string{"3", "4", `"five"`} {
				e := out[i+2]
				assert.Nil(t, e.Result, id)
				require.NotNil(t, e.Error, id)
				assert.Equal(t, LimitExceeded, e.Error.Code, id)
				assert.Equal(t, "response too large", e.Error.Message, id)
				assert.Equal(t, id, string(e.ID))
			}
			assert.Less(t, w.Body.Len(), maxBatchResponseBytes)
		})
	}
}

// Answers of exactly the bound are kept, and one byte more is refused.
func TestBatchResponseOfTheBound(t *testing.T) {
	s, _ := bigAnswers(t)
	around := post(s, bigCall(1, 0)).Body.Len() - len("\n")
	fits := post(s, list(bigCall(1, maxBatchResponseBytes-around)))
	assert.Equal(t, maxBatchResponseBytes+len("[]\n"), fits.Body.Len())
	over := post(s, list(bigCall(1, maxBatchResponseBytes-around+1)))
	assert.Contains(t, over.Body.String()[:min(200, over.Body.Len())], "response too large")
}

// A single call is not bounded, and a batch under the bound is written as the
// encoder writes a slice of responses.
func TestBatchResponseUnderTheBoundIsUnchanged(t *testing.T) {
	s, _ := bigAnswers(t)
	w := post(s, bigCall(1, maxBatchResponseBytes+1))
	assert.Greater(t, w.Body.Len(), maxBatchResponseBytes)
	assert.NotContains(t, w.Body.String()[:100], "error")

	w = post(s, list(bigCall(1, 3), `{"jsonrpc":"2.0","id":"<a>","method":"nope"}`))
	assert.Equal(t, `[{"jsonrpc":"2.0","result":"aaa","id":1},`+
		`{"jsonrpc":"2.0","error":{"code":-32601,"message":"method 'nope' not found"},"id":"\u003ca\u003e"}]`+"\n",
		w.Body.String())
}

// A version 2 notification has no answer to refuse, and does not run once the
// bound is passed.
func TestBatchNotificationAfterTheBound(t *testing.T) {
	s, ran := bigAnswers(t)
	w := post(s.V2(), list(bigCall(1, maxBatchResponseBytes), `{"jsonrpc":"2.0","method":"test_big","params":[1]}`))
	require.Equal(t, http.StatusOK, w.Code)
	assert.EqualValues(t, 1, ran.Load())
	assert.Equal(t, `[{"jsonrpc":"2.0","error":{"code":-32060,"message":"response too large"},"id":1}]`+"\n", w.Body.String())
}

// An answer that cannot be encoded fails alone.
func TestBatchAnswerThatCannotBeEncoded(t *testing.T) {
	restoreRegistry(t)
	RegisterMethod("test_broken", func(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) {
		return make(chan int), nil
	})
	s := NewServer(&mockStorage{latestHeight: 7}, zap.NewNop())
	t.Cleanup(s.Close)
	w := post(s, `[{"jsonrpc":"2.0","id":1,"method":"test_broken"},`+heightCall+`2}]`)
	assert.Equal(t, `[{"jsonrpc":"2.0","error":{"code":-32603,"message":"failed to encode response"},"id":1},`+
		heightResult+`2}]`+"\n", w.Body.String())
}
