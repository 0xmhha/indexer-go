package api

import (
	"net/http"

	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/mcp"
)

// MCPPath is where the Model Context Protocol is served over HTTP. It is not
// under /chains/{id}/: the process that serves it has one chain.
const MCPPath = "/mcp"

// mcpCORSHeaders are the request headers a page of an allowed origin may send
// to MCPPath.
const mcpCORSHeaders = "Accept, Authorization, Content-Type, X-API-Key, " +
	mcp.HeaderProtocolVersion + ", " + mcp.HeaderMethod + ", " + mcp.HeaderName

// mcpEndpoint answers MCPPath and passes every other path on.
func (s *Server) mcpEndpoint(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.RawPath
		if path == "" {
			path = r.URL.Path
		}
		if path != MCPPath {
			next.ServeHTTP(w, r)
			return
		}
		s.serveMCP(w, r)
	})
}

// serveMCP checks the origin and the key of a request and hands it to the MCP
// server.
//
// The origin is checked first (against DNS rebinding and pages of other
// sites): a request without one is not a browser's; one with an origin must
// be listed in api.allowed_origins by name, "*" counting for nothing here and
// the host of the server being no exception. The key is then required whatever
// api.enable_api_key_auth says, in X-API-Key or Authorization: Bearer only,
// and must hold agent_read.
func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "Origin")
	if origins := r.Header.Values("Origin"); len(origins) > 0 {
		if len(origins) > 1 || !s.origins.Listed(origins[0]) {
			mcp.RefuseHTTP(w, http.StatusForbidden, mcp.RefusedOrigin, "the origin is not allowed (api.allowed_origins)")
			return
		}
		if s.config.EnableCORS {
			w.Header().Set("Access-Control-Allow-Origin", origins[0])
			w.Header().Set("Access-Control-Expose-Headers", "Retry-After")
			// A preflight cannot carry a key.
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", mcpCORSHeaders)
				w.Header().Set("Access-Control-Max-Age", "300")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
	}
	// A URL is logged and kept in places a header is not, so a key in it is
	// refused even beside a good one in a header.
	if apimiddleware.HasQueryKey(r) {
		mcp.RefuseHTTP(w, http.StatusBadRequest, mcp.RefusedURLKey,
			"an API key is not accepted in the URL; send X-API-Key or Authorization: Bearer")
		return
	}
	scopes, _ := s.config.keyScopes() // validated by Config.Validate
	ctx, ok := apimiddleware.HeaderKeyIdentity(r, s.config.APIKeys, scopes)
	if !ok {
		reason := mcp.RefusedNoKey
		if apimiddleware.HasHeaderKey(r) {
			reason = mcp.RefusedUnknownKey
			s.logger.Warn("invalid API key", zap.String("path", MCPPath), zap.String("ip", r.RemoteAddr))
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		mcp.RefuseHTTP(w, http.StatusUnauthorized, reason,
			"a known API key (api.keys) is required in X-API-Key or Authorization: Bearer")
		return
	}
	label, _ := apimiddleware.APIKeyFromContext(ctx)
	if err := apimiddleware.RequireScope(ctx, apimiddleware.ScopeAgentRead); err != nil {
		mcp.RefuseHTTP(w, http.StatusForbidden, mcp.RefusedScope, "the agent_read scope is required (api.key_scopes)")
		return
	}
	principal := mcp.Principal{Label: label}
	for _, scope := range scopes[label] {
		principal.Scopes = append(principal.Scopes, string(scope))
	}
	s.mcp.ServeHTTPAs(w, r.WithContext(ctx), principal)
}
