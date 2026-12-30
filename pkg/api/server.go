package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/0xmhha/indexer-go/internal/api/etherscan"
	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"
)

// Server represents the API server
type Server struct {
	config   *Config
	logger   *zap.Logger
	storage  port.QueryStore
	eventBus *events.EventBus
	router   *chi.Mux
	server   *http.Server
	// subLimit counts the subscription connections of every GraphQL
	// subscription server: the root's and each chain's.
	subLimit *graphql.ConnectionLimit
	// statistics is the gate of the server's own chain.
	statistics *apimiddleware.StatisticGate
	rpcProxy   *rpcproxy.Proxy
	verifier   verifier.Verifier
	// verification is the root chain's, nil without one.
	verification        *verification.Service
	verificationTimeout time.Duration
	notificationService notifications.Service
	notificationStreams *notifications.Streams
	// services finds the feature services of the server's own chain.
	services func(name string) feature.Service
	chains   ChainStores
	// build, chain and schemaHash are what /version says: the running
	// build, and the server's own chain and GraphQL schema, both zero
	// without one.
	build      BuildInfo
	chain      ChainDescription
	schemaHash string
	// tickets is nil unless the server has a stream endpoint.
	tickets        *apimiddleware.TicketStore
	origins        apimiddleware.Origins
	trustedProxies []netip.Prefix

	// Background work the server stops: the rate limiter's cleanup and the
	// handlers of the root chain (api, nil without one) and of each chain.
	rateLimiter *apimiddleware.RateLimiter
	api         *chainAPI
	chainRoutes *chainRoutes
	queryReader port.QueryReaderLease
	etherscan   *etherscan.Handler
	// mcp answers MCPPath, nil when it is not served.
	mcp *mcp.Server
}

// ServerOptions contains optional configuration for the API server
type ServerOptions struct {
	RPCProxy *rpcproxy.Proxy
	Verifier verifier.Verifier
	// VerificationTimeout bounds the verifyContract mutation; zero means
	// verification.SyncTimeout(0).
	VerificationTimeout time.Duration
	NotificationService notifications.Service
	// NotificationStreams, when set, are served at SubscriptionStreamPath:
	// give them only where the notification service evaluates blocks.
	NotificationStreams *notifications.Streams
	// MCP, when set, is served at MCPPath to the API keys that hold
	// agent_read.
	MCP *mcp.Server
	// Chains serves the chains of multichain mode under /chains/{id}/.
	// The server then has no store of its own (store is nil) and serves no
	// GraphQL, JSON-RPC or Etherscan API at the root.
	Chains ChainStores
	// Build identifies the running build in /version.
	Build BuildInfo
	// Chain describes the server's own chain in /version; the chains of
	// multichain mode are described by Chains (ChainDescriptions).
	Chain ChainDescription
	// Services returns the server's own chain's running feature service of a
	// name; the chains of multichain mode give theirs through Chains
	// (ChainServices).
	Services func(name string) feature.Service

	// ticketClock replaces time.Now for ticket expiry (tests).
	ticketClock func() time.Time
}

// NewServer creates a new API server
func NewServer(config *Config, logger *zap.Logger, store port.QueryStore) (*Server, error) {
	return NewServerWithOptions(config, logger, store, nil)
}

// msgExecutionTimeAboveWriteTimeout is logged at startup for an execution time
// limit that ends queries after the server can no longer answer them.
const msgExecutionTimeAboveWriteTimeout = "api.graphql.max_execution_time is not below the HTTP write timeout: a query that runs that long cannot be answered"

// msgJSONRPCTimeAboveWriteTimeout is the same for JSON-RPC requests.
const msgJSONRPCTimeAboveWriteTimeout = "api.jsonrpc.max_execution_time is not below the HTTP write timeout: a request that runs that long cannot be answered"

// NewServerWithOptions creates a new API server with optional configurations
func NewServerWithOptions(config *Config, logger *zap.Logger, store port.QueryStore, opts *ServerOptions) (*Server, error) {
	// Validate configuration
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	trusted, err := apimiddleware.ParseTrustedProxies(config.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	if config.EnableGraphQL && config.GraphQLMaxExecutionTime >= config.WriteTimeout {
		logger.Warn(msgExecutionTimeAboveWriteTimeout,
			zap.Duration("max_execution_time", config.GraphQLMaxExecutionTime), zap.Duration("write_timeout", config.WriteTimeout))
	}
	if config.servesJSONRPC() && config.JSONRPCMaxExecutionTime >= config.WriteTimeout {
		logger.Warn(msgJSONRPCTimeAboveWriteTimeout,
			zap.Duration("max_execution_time", config.JSONRPCMaxExecutionTime), zap.Duration("write_timeout", config.WriteTimeout))
	}
	s := &Server{
		config:         config,
		logger:         logger,
		storage:        store,
		router:         chi.NewRouter(),
		origins:        apimiddleware.NewOrigins(config.AllowedOrigins),
		trustedProxies: trusted,
		subLimit:       graphql.NewClientConnectionLimit(config.GraphQLMaxSubscriptionConnections, config.MaxSubscriptionConnectionsPerClient),
	}
	ready := false
	defer func() {
		if !ready && s.queryReader != nil {
			s.queryReader.Close()
		}
	}()
	if config.ReserveQueryReader {
		if s.queryReader, err = reserveQueryReader(store); err != nil {
			return nil, fmt.Errorf("reserve API query reader: %w", err)
		}
	}

	// Set optional RPC Proxy before setting up routes
	if opts != nil && opts.RPCProxy != nil {
		s.rpcProxy = opts.RPCProxy
		logger.Info("RPC Proxy configured for API server")
	}

	// Set optional Verifier for Etherscan API
	if opts != nil && opts.Verifier != nil {
		s.verifier = opts.Verifier
		logger.Info("Verifier configured for Etherscan API")
	}
	if opts != nil {
		s.verificationTimeout = opts.VerificationTimeout
	}

	// Set optional Notification Service
	if opts != nil && opts.NotificationService != nil {
		s.notificationService = opts.NotificationService
		logger.Info("Notification service configured for API server")
	}
	if opts != nil {
		s.notificationStreams = opts.NotificationStreams
	}

	if opts != nil && opts.Chains != nil {
		s.chains = opts.Chains
	}
	if opts != nil {
		s.build, s.chain = opts.Build, opts.Chain
		s.services = opts.Services
		if !config.HealthOnly {
			s.mcp = opts.MCP
		}
	}

	if s.servesStream() {
		var clock func() time.Time
		if opts != nil {
			clock = opts.ticketClock
		}
		s.tickets = apimiddleware.NewTicketStore(clock, nil)
	}

	// Setup middleware
	s.setupMiddleware()

	// Setup routes
	s.setupRoutes()

	// Create HTTP server
	s.server = &http.Server{
		Addr:           config.Address(),
		Handler:        s.router,
		ReadTimeout:    config.ReadTimeout,
		WriteTimeout:   config.WriteTimeout,
		IdleTimeout:    config.IdleTimeout,
		MaxHeaderBytes: config.MaxHeaderBytes,
	}

	ready = true
	return s, nil
}

// reserveQueryReader reserves the reader of a store that offers one, nil for
// other stores.
func reserveQueryReader(store port.QueryStore) (port.QueryReaderLease, error) {
	reserver, ok := store.(port.QueryReaderReserver)
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return reserver.ReserveQueryReader(ctx)
}

// SetEventBus sets the EventBus for the server (optional)
func (s *Server) SetEventBus(bus *events.EventBus) {
	s.eventBus = bus

	// Set EventBus for GraphQL Subscription server if it exists
	if s.api != nil && s.api.sub != nil {
		s.api.sub.SetEventBus(bus)
		s.logger.Info("EventBus set for GraphQL subscriptions")
	}
}

// SetRPCProxy sets the RPC Proxy for the server (enables contract call queries)
func (s *Server) SetRPCProxy(proxy *rpcproxy.Proxy) {
	s.rpcProxy = proxy
	s.logger.Info("RPC Proxy set for API server")
}

// SetNotificationService sets the notification service for the server
func (s *Server) SetNotificationService(service notifications.Service) {
	s.notificationService = service
	s.logger.Info("Notification service set for API server")
}

// setupMiddleware configures the middleware stack
func (s *Server) setupMiddleware() {
	// Recovery middleware (must be first)
	s.router.Use(apimiddleware.Recovery(s.logger))
	if s.queryReader != nil {
		s.router.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(s.queryReader.Context(r.Context())))
			})
		})
	}

	// Request ID middleware
	s.router.Use(middleware.RequestID)

	// Client address: the peer, or the client a trusted proxy forwarded
	// for (api.trusted_proxies); logs and the rate limit use it
	s.router.Use(apimiddleware.ClientIP(s.trustedProxies, s.logger))

	// Logger middleware
	s.router.Use(apimiddleware.LoggerWithLevel(s.logger))

	// Recoverer middleware (chi's built-in)
	s.router.Use(middleware.Recoverer)

	// Rate limiting middleware (if enabled)
	if s.config.EnableRateLimit {
		s.rateLimiter = apimiddleware.NewRateLimiter(s.config.RateLimitPerSecond, s.config.RateLimitBurst, s.logger)
		s.router.Use(s.rateLimiter.Middleware())
		s.logger.Info("rate limiting enabled",
			zap.Float64("rate_per_second", s.config.RateLimitPerSecond),
			zap.Int("burst", s.config.RateLimitBurst),
		)
	}

	// MCPPath has its own origin, CORS and key rules, so it is answered
	// here, under the rate limit and before those of the other paths.
	if s.mcp != nil {
		s.router.Use(s.mcpEndpoint)
		s.logger.Info("MCP endpoint registered", zap.String("path", MCPPath))
	}

	// CORS answers a browser's preflight (which cannot carry an API key)
	// and marks every response to an allowed origin, so it runs before the
	// API key middleware; the other requests still need their key.
	if s.config.EnableCORS {
		s.router.Use(apimiddleware.CORS(s.origins))
	}

	// A browser's WebSocket request presents a ticket instead of a key; it
	// is redeemed before the API key middleware, on the stream paths only.
	if s.tickets != nil {
		s.router.Use(apimiddleware.TicketAuth(s.tickets, s.isStreamUpgrade))
	}

	// API key authentication middleware (if enabled)
	scopes, _ := s.config.keyScopes() // validated by Config.Validate
	if s.config.EnableAPIKeyAuth {
		authCfg := apimiddleware.AuthConfig{
			APIKeys:   s.config.APIKeys,
			KeyScopes: scopes,
			AllowedPaths: map[string]bool{
				healthPath:  true,
				versionPath: true,
				metricsPath: true,
			},
		}
		s.router.Use(apimiddleware.APIKeyAuth(authCfg, s.logger))
		s.logger.Info("API key authentication enabled",
			zap.Int("configured_keys", len(s.config.APIKeys)),
		)
	} else if len(s.config.APIKeys) > 0 {
		// Keys identify callers of the operations that need one (the
		// notification API); the rest of the API stays open.
		s.router.Use(apimiddleware.APIKeyIdentifyScoped(s.config.APIKeys, scopes, s.logger))
		s.logger.Info("API keys configured for protected operations", zap.Int("configured_keys", len(s.config.APIKeys)))
	}

	// The stream paths still take a key in the query; the next release will
	// not, so the label of such a key is told once. It runs after the API
	// key middleware, which names the label.
	if s.tickets != nil {
		s.router.Use(apimiddleware.WarnQueryKey(s.isStreamUpgrade, TicketPath, s.logger))
	}
}

// setupRoutes configures the API routes
func (s *Server) setupRoutes() {
	// Health check endpoint
	s.router.Get(healthPath, s.handleHealth)

	// API version endpoint
	s.router.Get(versionPath, func(w http.ResponseWriter, r *http.Request) {
		// Built per request: the schema hash is set when the chain is mounted.
		s.versionHandler(s.chain, s.schemaHash)(w, r)
	})

	// Prometheus metrics endpoint
	s.router.Handle(metricsPath, promhttp.Handler())

	// EventBus subscriber stats endpoint (if EventBus is configured)
	s.router.Get(subscribersPath, s.handleSubscribers)

	if s.config.HealthOnly {
		s.logger.Info("API endpoints are served by other processes (health and metrics only)")
		return
	}

	if s.tickets != nil {
		s.router.Post(TicketPath, s.handleIssueTicket)
		s.logger.Info("WebSocket ticket endpoint registered", zap.String("path", TicketPath))
	}

	if s.chains != nil {
		s.mountChainRoutes(s.chains)
	}
	if s.storage == nil {
		// Multichain mode: every chain's API is under /chains/{id}/.
		return
	}
	s.mountRootChain()
}

// HealthResponse represents the health check response
type HealthResponse struct {
	Status    string              `json:"status"`
	Timestamp string              `json:"timestamp"`
	EventBus  *EventBusHealthInfo `json:"eventbus,omitempty"`
}

// EventBusHealthInfo contains EventBus health information
type EventBusHealthInfo struct {
	Subscribers     int    `json:"subscribers"`
	TotalEvents     uint64 `json:"total_events"`
	TotalDeliveries uint64 `json:"total_deliveries"`
	DroppedEvents   uint64 `json:"dropped_events"`
}

// handleHealth handles the health check endpoint
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	response := HealthResponse{
		Status:    "ok",
		Timestamp: time.Now().Format(time.RFC3339),
	}

	// Add EventBus health info if available
	if s.eventBus != nil {
		totalEvents, totalDeliveries, droppedEvents := s.eventBus.Stats()
		response.EventBus = &EventBusHealthInfo{
			Subscribers:     s.eventBus.SubscriberCount(),
			TotalEvents:     totalEvents,
			TotalDeliveries: totalDeliveries,
			DroppedEvents:   droppedEvents,
		}
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

// SubscribersResponse represents the subscribers list response
type SubscribersResponse struct {
	TotalCount  int                     `json:"total_count"`
	Subscribers []events.SubscriberInfo `json:"subscribers"`
}

// handleSubscribers handles the subscribers endpoint
func (s *Server) handleSubscribers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Subscriber details are operational data: ops_admin only.
	if err := apimiddleware.RequireScope(r.Context(), apimiddleware.ScopeOpsAdmin); err != nil {
		status, msg := http.StatusForbidden, "the ops_admin scope is required (api.key_scopes)"
		if errors.Is(err, apimiddleware.ErrNoAPIKey) {
			status, msg = http.StatusUnauthorized, "an API key is required"
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
		return
	}

	// Check if EventBus is configured
	if s.eventBus == nil {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "EventBus not configured",
		})
		return
	}

	// Get all subscriber info
	subscribers := s.eventBus.GetAllSubscriberInfo()

	response := SubscribersResponse{
		TotalCount:  len(subscribers),
		Subscribers: subscribers,
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

// Start starts the API server
func (s *Server) Start() error {
	s.logger.Info("starting API server",
		zap.String("address", s.config.Address()),
		zap.Bool("graphql", s.config.EnableGraphQL),
		zap.Bool("jsonrpc", s.config.EnableJSONRPC),
		zap.Bool("mcp", s.mcp != nil),
	)

	if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("server failed: %w", err)
	}

	return nil
}

// Stop gracefully stops the API server, waiting for the HTTP server until ctx
// ends or the shutdown timeout passes. It can be called again, also while
// another call runs; it then waits for the background work that call is
// stopping, whatever its own ctx.
func (s *Server) Stop(ctx context.Context) error {
	s.logger.Info("stopping API server")

	// Create shutdown context with timeout
	shutdownCtx, cancel := context.WithTimeout(ctx, s.config.ShutdownTimeout)
	defer cancel()

	// A running compile must not hold the shutdown: cancel before waiting
	// for the requests.
	if s.verification != nil {
		s.verification.Cancel()
	}

	// Shutdown server
	defer s.stopBackground()
	if err := s.server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server shutdown failed: %w", err)
	}

	s.logger.Info("API server stopped gracefully")
	return nil
}

// stopBackground stops the goroutines the server started besides the HTTP
// server: the rate limiter's cleanup and those of the API handlers.
func (s *Server) stopBackground() {
	if s.rateLimiter != nil {
		s.rateLimiter.Stop()
	}
	if s.api != nil {
		s.api.Close()
	}
	if s.chainRoutes != nil {
		s.chainRoutes.close()
	}
	if s.queryReader != nil {
		s.queryReader.Close()
	}
	if s.etherscan != nil {
		s.etherscan.Close()
	}
}

// Router returns the underlying chi router (for testing)
func (s *Server) Router() *chi.Mux {
	return s.router
}

// ReservedQueryReaders reports the logical short-read reservation (0 or 1).
// It is part of the existing Store's pool budget, not an additional pool.
func (s *Server) ReservedQueryReaders() int {
	if s.queryReader != nil {
		return 1
	}
	return 0
}
