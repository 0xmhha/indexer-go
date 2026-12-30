package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	gws "github.com/gorilla/websocket"
	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
)

// TicketPath is where an API key is exchanged for a single-use ticket that
// opens a stream connection: GET SubscriptionStreamPath?ticket=..., also
// under /chains/{id}. A ticket is known only to the process that issued it.
const TicketPath = "/v1/auth/ws-ticket"

// queryKeyRefusal answers a request of a stream path with a key in its URL.
const queryKeyRefusal = "an API key is not accepted in the URL of this path: send it in " +
	apimiddleware.APIKeyHeader + " or Authorization: Bearer, or exchange it for a ticket at POST " + TicketPath

// ticketResponse is the body of an issued ticket.
type ticketResponse struct {
	Ticket           string    `json:"ticket"`
	ExpiresAt        time.Time `json:"expiresAt"`
	ExpiresInSeconds int       `json:"expiresInSeconds"`
}

// servesStream reports whether the server has a stream endpoint, at the root
// or under its chains.
func (s *Server) servesStream() bool {
	if s.config.HealthOnly {
		return false
	}
	if _, ok := s.chains.(ChainNotifications); ok {
		return true
	}
	return s.storage != nil && s.notificationStreams != nil
}

// isStreamUpgrade reports whether r is a WebSocket upgrade of exactly a
// stream endpoint of this server.
func (s *Server) isStreamUpgrade(r *http.Request) bool {
	return r.Method == http.MethodGet && gws.IsWebSocketUpgrade(r) && s.isStreamPath(r)
}

// isStreamPath reports whether r names exactly a stream endpoint of this
// server, with any method. It compares the string the router matches:
// RawPath when it is set, else Path.
func (s *Server) isStreamPath(r *http.Request) bool {
	path := r.URL.RawPath
	if path == "" {
		path = r.URL.Path
	}
	if path == SubscriptionStreamPath {
		return s.storage != nil && s.notificationStreams != nil
	}
	if _, ok := s.chains.(ChainNotifications); !ok {
		return false
	}
	rest, underChains := strings.CutPrefix(path, "/chains/")
	id, ok := strings.CutSuffix(rest, SubscriptionStreamPath)
	return underChains && ok && id != "" && !strings.Contains(id, "/")
}

// handleIssueTicket exchanges the API key in X-API-Key or Authorization:
// Bearer for a ticket. A key in the query is not accepted here.
func (s *Server) handleIssueTicket(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	scopes, _ := s.config.keyScopes() // validated by Config.Validate
	ctx, ok := apimiddleware.HeaderKeyIdentity(r, s.config.APIKeys, scopes)
	if !ok {
		apimiddleware.WriteCodedError(w, http.StatusUnauthorized, "UNAUTHENTICATED",
			"an API key (api.keys) is required in X-API-Key or Authorization: Bearer")
		return
	}
	if err := apimiddleware.RequireScope(ctx, apimiddleware.ScopeNotifyWrite); err != nil {
		apimiddleware.WriteCodedError(w, http.StatusForbidden, "FORBIDDEN", "the notify_write scope is required (api.key_scopes)")
		return
	}
	ticket, expires, err := s.tickets.Issue(ctx)
	switch {
	case errors.Is(err, apimiddleware.ErrTooManyTickets):
		apimiddleware.WriteCodedError(w, http.StatusTooManyRequests, "TOO_MANY_TICKETS", err.Error())
		return
	case err != nil:
		s.logger.Error("failed to issue a WebSocket ticket", zap.Error(err))
		apimiddleware.WriteCodedError(w, http.StatusInternalServerError, "INTERNAL", "a ticket could not be issued")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(ticketResponse{
		Ticket:           ticket,
		ExpiresAt:        expires.UTC(),
		ExpiresInSeconds: int(apimiddleware.TicketTTL / time.Second),
	})
}
