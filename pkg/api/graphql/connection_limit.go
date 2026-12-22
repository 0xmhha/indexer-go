package graphql

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

// ConnectionLimit bounds the open subscription connections of the servers
// that share it (api.graphql.max_subscription_connections). A nil
// ConnectionLimit sets no bound.
type ConnectionLimit struct {
	max  int64
	open atomic.Int64
}

// NewConnectionLimit returns a limit of max open connections, nil (no
// bound) when max is 0.
func NewConnectionLimit(max int) *ConnectionLimit {
	if max <= 0 {
		return nil
	}
	return &ConnectionLimit{max: int64(max)}
}

// refuseOverLimit answers an upgrade request over the connection limit, in
// the form the notification stream refuses a key's extra connections.
func refuseOverLimit(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": "SUBSCRIPTION_REFUSED", "error": "too many connections"})
}

// acquire takes a connection slot; false when all are taken. Each acquire
// that returns true is matched by one release.
func (l *ConnectionLimit) acquire() bool {
	if l == nil {
		return true
	}
	for {
		n := l.open.Load()
		if n >= l.max {
			return false
		}
		if l.open.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (l *ConnectionLimit) release() {
	if l != nil {
		l.open.Add(-1)
	}
}
