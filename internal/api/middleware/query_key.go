package middleware

import "net/http"

// RefuseQueryKey returns a middleware that answers 401 with message to a
// request refuses selects that names the key parameter in its query. The
// key is not read, so a known and an unknown one get the same answer, also
// beside a key in a header. It runs before the ticket and API key
// middleware, so a ticket of the request is not used up.
func RefuseQueryKey(refuses func(*http.Request) bool, message string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if refuses(r) && HasQueryKey(r) {
				WriteCodedError(w, http.StatusUnauthorized, "UNAUTHENTICATED", message)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
