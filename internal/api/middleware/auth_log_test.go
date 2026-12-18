package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// The api_key query argument is accepted for browser WebSockets, so it must
// never reach a log entry, valid or not.
func TestAPIKeyQueryArgumentIsNotLogged(t *testing.T) {
	const fake = "fake-query-key-0123456789"
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, valid := range []bool{true, false} {
		t.Run(fmt.Sprintf("valid=%v", valid), func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			keys := map[string]string{"another-key-0123456789abc": "ops"}
			if valid {
				keys[fake] = "web"
			}
			for _, mw := range []func(http.Handler) http.Handler{
				APIKeyAuth(AuthConfig{APIKeys: keys}, zap.New(core)),
				APIKeyIdentify(keys, zap.New(core)),
			} {
				req := httptest.NewRequest(http.MethodGet, "/graphql/ws?api_key="+fake, nil)
				mw(next).ServeHTTP(httptest.NewRecorder(), req)
			}
			for _, e := range logs.All() {
				all := e.Message
				for _, f := range e.Context {
					all += " " + f.String + fmt.Sprint(f.Interface)
				}
				assert.NotContains(t, all, fake)
			}
		})
	}
}
