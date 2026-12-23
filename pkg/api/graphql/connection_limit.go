package graphql

import (
	"encoding/json"
	"net/http"
	"sync"
)

// ConnectionLimit bounds the open subscription connections of the servers
// that share it (api.graphql.max_subscription_connections and
// api.max_subscription_connections_per_client). A nil ConnectionLimit sets
// no bound.
type ConnectionLimit struct {
	max, perClient int // 0: no bound

	mu      sync.Mutex
	open    int
	clients map[string]int // open connections per client address; no zeros
}

// NewConnectionLimit returns a limit of max open connections, nil (no
// bound) when max is 0.
func NewConnectionLimit(max int) *ConnectionLimit {
	return NewClientConnectionLimit(max, 0)
}

// NewClientConnectionLimit returns a limit of max open connections and of
// perClient of them for each client address (0: no bound), nil when both are.
func NewClientConnectionLimit(max, perClient int) *ConnectionLimit {
	if max <= 0 && perClient <= 0 {
		return nil
	}
	return &ConnectionLimit{max: max, perClient: perClient, clients: make(map[string]int)}
}

// refuseOverLimit answers an upgrade request over the connection limit, in
// the form the notification stream refuses a key's extra connections.
func refuseOverLimit(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": "SUBSCRIPTION_REFUSED", "error": "too many connections"})
}

// acquire takes a connection slot for client; false when a bound is reached.
// Each acquire that returns true is matched by one release of the client.
func (l *ConnectionLimit) acquire(client string) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.max > 0 && l.open >= l.max {
		return false
	}
	if l.perClient > 0 {
		if l.clients[client] >= l.perClient {
			return false
		}
		l.clients[client]++
	}
	l.open++
	return true
}

func (l *ConnectionLimit) release(client string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open--
	if l.perClient > 0 {
		if l.clients[client]--; l.clients[client] <= 0 {
			delete(l.clients, client)
		}
	}
}
