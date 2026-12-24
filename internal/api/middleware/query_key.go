package middleware

import (
	"net/http"
	"sync"

	"go.uber.org/zap"
)

// msgQueryKeyDeprecated is the warning of WarnQueryKey.
const msgQueryKeyDeprecated = "API key in the query of the notification stream is deprecated and the next release refuses it there; " +
	"browsers exchange the key for a ticket, other clients send the X-API-Key header"

// WarnQueryKey returns a middleware that logs a warning when a request
// accepts selects was authenticated by a key in its query, once per key
// label. replacement is the ticket endpoint the warning names. Neither the
// key nor the query is logged, and the request is served as before.
//
// It runs after the API key middleware: only the label of an accepted key
// is recorded, so the labels held are at most the configured ones.
func WarnQueryKey(accepts func(*http.Request) bool, replacement string, logger *zap.Logger) func(http.Handler) http.Handler {
	var (
		mu     sync.Mutex
		warned = map[string]struct{}{}
	)
	first := func(label string) bool {
		mu.Lock()
		defer mu.Unlock()
		if _, ok := warned[label]; ok {
			return false
		}
		warned[label] = struct{}{}
		return true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if label, ok := APIKeyFromContext(r.Context()); ok && accepts(r) && authenticatedByQuery(r) && first(label) {
				logger.Warn(msgQueryKeyDeprecated,
					zap.String("key_label", label),
					zap.String("replacement", replacement),
				)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// authenticatedByQuery reports whether the key requestAPIKey reads from r is
// the one of the query: the X-API-Key header comes before it.
func authenticatedByQuery(r *http.Request) bool {
	return r.Header.Get(APIKeyHeader) == "" && r.URL.Query().Get(apiKeyQueryParam) != ""
}
