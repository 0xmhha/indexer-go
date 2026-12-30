package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// TestRefuseQueryKey: a selected request naming the key in its query is
// answered before the handler; the others are served.
func TestRefuseQueryKey(t *testing.T) {
	served := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	selected := func(r *http.Request) bool { return r.URL.Path == "/stream" }
	handler := RefuseQueryKey(selected, "use a header")(served)

	for target, want := range map[string]int{
		"/stream?api_key=some-key":  http.StatusUnauthorized,
		"/stream?api_key":           http.StatusUnauthorized,
		"/stream?x=1;api_key=a":     http.StatusUnauthorized,
		"/stream?ticket=t":          http.StatusNoContent,
		"/stream":                   http.StatusNoContent,
		"/graphql?api_key=some-key": http.StatusNoContent,
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		assert.Equal(t, want, w.Code, target)
		if want == http.StatusUnauthorized {
			assert.JSONEq(t, `{"code":"UNAUTHENTICATED","error":"use a header"}`, w.Body.String(), target)
		}
	}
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
