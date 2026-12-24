package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// TestWarnQueryKeyOnceUnderConcurrency: concurrent requests of a label log
// one warning.
func TestWarnQueryKeyOnceUnderConcurrency(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	labels := []string{"ops", "web"}
	served := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	handler := WarnQueryKey(func(*http.Request) bool { return true }, "/tickets", zap.New(core))(served)

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/stream?api_key=some-key", nil)
			req = req.WithContext(WithAPIKeyLabel(req.Context(), labels[i%len(labels)]))
			handler.ServeHTTP(httptest.NewRecorder(), req)
		}()
	}
	wg.Wait()

	require.Equal(t, len(labels), logs.Len())
}

// TestRecoveryDoesNotLogTheQueryKey: the panic entry of a request names its
// path, not its query.
func TestRecoveryDoesNotLogTheQueryKey(t *testing.T) {
	const fake = "fake-query-key-0123456789"
	core, logs := observer.New(zap.DebugLevel)
	panicking := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("handler failed") })
	req := httptest.NewRequest(http.MethodGet, "/v1/subscriptions/stream?api_key="+fake, nil)

	Recovery(zap.New(core))(panicking).ServeHTTP(httptest.NewRecorder(), req)

	require.Equal(t, 1, logs.Len())
	assert.NotContains(t, fmt.Sprintf("%v", logs.All()[0].ContextMap()), fake)
}
