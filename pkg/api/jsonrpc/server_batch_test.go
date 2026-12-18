package jsonrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
)

func batchBody(n int) *bytes.Reader {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"getLatestHeight","params":[]}`, i)
	}
	return bytes.NewReader([]byte("[" + strings.Join(items, ",") + "]"))
}

// countingStore counts getLatestHeight reads and runs onRead after each.
type countingStore struct {
	*mockStorage
	reads  atomic.Int32
	onRead func(n int32)
}

func (s *countingStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	n := s.reads.Add(1)
	if s.onRead != nil {
		s.onRead(n)
	}
	return s.mockStorage.GetLatestHeight(ctx)
}

func TestBatchChargesPerItem(t *testing.T) {
	store := &countingStore{mockStorage: &mockStorage{latestHeight: 7}}
	server := NewServer(store, zap.NewNop())
	t.Cleanup(server.Close)
	defer server.Close()
	limiter := middleware.NewRateLimiter(5, 10, zap.NewNop())
	defer limiter.Stop()
	h := limiter.Middleware()(server)

	do := func(n int) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/rpc", batchBody(n))
		r.RemoteAddr = "192.0.2.10:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	// 11 items need 11 tokens; the bucket holds 10.
	w := do(11)
	require.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Equal(t, "1", w.Header().Get("Retry-After"))
	var resp Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	require.NotNil(t, resp.Error)
	assert.Equal(t, RateLimited, resp.Error.Code)
	assert.Zero(t, store.reads.Load(), "no item ran")

	// Another client's 10 items use exactly its burst.
	r := httptest.NewRequest(http.MethodPost, "/rpc", batchBody(10))
	r.RemoteAddr = "192.0.2.11:1234"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	assert.EqualValues(t, 10, store.reads.Load())
}

func TestBatchStopsWhenClientGone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &countingStore{mockStorage: &mockStorage{latestHeight: 7}}
	store.onRead = func(n int32) {
		if n == 3 {
			cancel() // the client disconnects during the third item
		}
	}
	server := NewServer(store, zap.NewNop())
	t.Cleanup(server.Close)
	defer server.Close()

	r := httptest.NewRequest(http.MethodPost, "/rpc", batchBody(50)).WithContext(ctx)
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)

	assert.EqualValues(t, 3, store.reads.Load(), "items after the disconnect did not run")
	assert.Empty(t, w.Body.String(), "nothing is written to a client that left")
}

func TestBatchWithoutLimiterIsUnchanged(t *testing.T) {
	store := &countingStore{mockStorage: &mockStorage{latestHeight: 7}}
	server := NewServer(store, zap.NewNop())
	t.Cleanup(server.Close)
	defer server.Close()

	w := httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/rpc", batchBody(100)))
	require.Equal(t, http.StatusOK, w.Code)
	var out []Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	assert.Len(t, out, 100)
	assert.EqualValues(t, 100, store.reads.Load())
}
