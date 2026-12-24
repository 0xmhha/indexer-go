package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
)

// The fixed paths of the server.
const (
	healthPath      = "/health"
	metricsPath     = "/metrics"
	subscribersPath = "/subscribers"
	etherscanPath   = "/api"
	graphqlWSPath   = "/graphql/ws"
	chainsPath      = "/chains"

	// The version paths are under the JSON-RPC path.
	jsonRPCV1Suffix = "/" + string(jsonrpc.ProtocolV1)
	jsonRPCV2Suffix = "/" + string(jsonrpc.ProtocolV2)
)

// mountJSONRPC mounts a chain's JSON-RPC API: path and path/v1 serve version
// 1, path/v2 version 2, and each version's OpenRPC document has its path.
// serve returns the handler that runs what pick selects of the chain's
// server.
func mountJSONRPC(router chi.Router, path, documentPath string,
	serve func(pick func(*jsonrpc.Server) http.Handler) http.HandlerFunc) {
	v1 := serve(func(s *jsonrpc.Server) http.Handler { return s })
	router.Post(path, v1)
	router.Post(path+jsonRPCV1Suffix, v1)
	router.Post(path+jsonRPCV2Suffix, serve(func(s *jsonrpc.Server) http.Handler { return s.V2() }))
	router.Get(documentPath, serve(func(s *jsonrpc.Server) http.Handler { return http.HandlerFunc(s.ServeOpenRPC) }))
	router.Get(path+jsonRPCV2Suffix+openRPCPath, serve(func(s *jsonrpc.Server) http.Handler {
		return http.HandlerFunc(s.V2().ServeOpenRPC)
	}))
}

// servesJSONRPC reports whether the server has a JSON-RPC API.
func (c *Config) servesJSONRPC() bool { return c.EnableJSONRPC && !c.HealthOnly && !c.DeclaredOnly }

// jsonRPCPath is JSONRPCPath without trailing slashes.
func (c *Config) jsonRPCPath() string { return strings.TrimRight(c.JSONRPCPath, "/") }

// restPath is the prefix of the REST API.
func (c *Config) restPath() string {
	if path := strings.TrimRight(c.RESTPath, "/"); path != "" {
		return path
	}
	return constants.DefaultRESTPath
}

// checkJSONRPCPath refuses a JSON-RPC path that is no path, or under which a
// version path would take a path the server serves something else on.
func (c *Config) checkJSONRPCPath() error {
	base := c.jsonRPCPath()
	if !strings.HasPrefix(c.JSONRPCPath, "/") || base == "" {
		return errors.New(`the JSON-RPC path must begin with "/" and cannot be "/"`)
	}
	taken := map[string]bool{
		healthPath: true, versionPath: true, metricsPath: true, subscribersPath: true,
		openRPCPath: true, etherscanPath: true, graphqlWSPath: true, chainsPath: true,
		TicketPath: true, SubscriptionStreamPath: true,
	}
	if c.EnableGraphQL {
		taken[c.GraphQLPath], taken[c.GraphQLPlaygroundPath] = true, true
	}
	routed := map[string]bool{}
	for _, r := range registeredRoutes() {
		routed[r.key()] = true
	}
	for _, suffix := range []string{"", jsonRPCV1Suffix, jsonRPCV2Suffix, jsonRPCV2Suffix + openRPCPath} {
		path := base + suffix
		underREST := c.EnableREST && (path == c.restPath() || strings.HasPrefix(path, c.restPath()+"/"))
		method := http.MethodPost
		if strings.HasSuffix(suffix, openRPCPath) {
			method = http.MethodGet
		}
		if taken[path] || routed[Route{Method: method, Pattern: path}.key()] || underREST || strings.HasPrefix(path, chainsPath+"/") {
			return fmt.Errorf("the JSON-RPC path %q collides with another path of the server at %q", c.JSONRPCPath, path)
		}
	}
	return nil
}
