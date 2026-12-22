package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/api/rest"
	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// ChainStores gives the API the chains of multichain mode, each indexed
// into its own database (refactoring plan R2-8). multichain.Manager
// implements it.
type ChainStores interface {
	// ChainStore returns the store and event bus of a running chain.
	ChainStore(id string) (port.QueryStore, *events.EventBus, bool)
	// ListChains describes the registered chains.
	ListChains() []*multichain.ChainInfo
}

// ChainNotifications is implemented by ChainStores whose chains run their
// own notification services: each chain's notification API (GraphQL,
// JSON-RPC) and stream (/chains/{id}/v1/subscriptions/stream) are that
// chain's.
type ChainNotifications interface {
	ChainNotifications(id string) (notifications.Service, *notifications.Streams, bool)
}

// chainRoutes serves every chain's API under /chains/{id}/: graphql,
// graphql/ws (subscriptions), playground and rpc. The handlers of a chain
// are built from its store when first requested and rebuilt when the chain
// restarts with a new store.
type chainRoutes struct {
	chains         ChainStores
	logger         *zap.Logger
	keepAlive      bool
	reserveReaders bool
	direct         bool
	// subLimit is the server's, shared by every chain's subscription server.
	subLimit         *graphql.ConnectionLimit
	maxSubscriptions int
	// declaredOnly serves each chain as an indexer of declared data
	// (indexer.mode declared): GraphQL extensions only, no JSON-RPC or
	// REST, like the single-chain server.
	declaredOnly bool

	streamOutbox func(port.QueryStore) port.Outbox

	limits  graphql.Limits
	origins apimiddleware.Origins

	// maxFiltersPerClient caps each chain's active JSON-RPC filters per
	// client address (api.jsonrpc.max_filters_per_client).
	maxFiltersPerClient int

	mu       sync.Mutex
	handlers map[string]*chainHandlers
}

// chainHandlers are one chain's API handlers over one store.
type chainHandlers struct {
	store       port.QueryStore
	queryReader port.QueryReaderLease
	graphql     *graphql.Handler
	sub         http.Handler
	subServer   *graphql.SubscriptionServer // owns sub's engine; stop closes it
	rpc         *jsonrpc.Server
	rest        http.Handler
	routes      map[string]http.Handler // registered routes by method and pattern
	// streams serves the chain's notification stream; nil without one.
	streams *subscriptionStreams
}

// streamHandler is the chain's notification stream, 404 without one.
func (h *chainHandlers) streamHandler() http.Handler {
	if h.streams == nil {
		return http.NotFoundHandler()
	}
	return h.streams
}

// stop ends the handlers' background work and stream connections.
func (h *chainHandlers) stop() {
	if h.subServer != nil {
		h.subServer.Close()
	}
	if h.queryReader != nil {
		h.queryReader.Close()
	}
	h.rpc.Close()
	if h.streams != nil {
		h.streams.close()
	}
}

func (s *Server) mountChainRoutes(chains ChainStores) {
	cr := &chainRoutes{
		chains:         chains,
		logger:         s.logger,
		keepAlive:      s.config.EnableWebSocketKeepAlive,
		reserveReaders: s.config.ReserveQueryReader,
		direct:         s.config.DirectSubscriptions,
		declaredOnly:   s.config.DeclaredOnly,
		handlers:       map[string]*chainHandlers{},
		limits:         s.graphqlLimits(),
		origins:        s.origins,

		subLimit:         s.subLimit,
		maxSubscriptions: s.config.GraphQLMaxSubscriptionsPerConnection,

		maxFiltersPerClient: s.config.JSONRPCMaxFiltersPerClient,

		streamOutbox: s.streamOutbox,
	}
	s.chainRoutes = cr
	s.router.Get("/chains", cr.list)
	if s.config.EnableGraphQL {
		s.router.Handle("/chains/{id}/graphql", cr.serve(func(h *chainHandlers) http.Handler { return h.graphql }))
		s.router.Get("/chains/{id}/graphql/ws", cr.serve(func(h *chainHandlers) http.Handler { return h.sub }))
		s.router.Get("/chains/{id}/playground", cr.serve(func(h *chainHandlers) http.Handler { return h.graphql.PlaygroundHandler() }))
	}
	if s.config.EnableJSONRPC && !cr.declaredOnly {
		s.router.Post("/chains/{id}/rpc", cr.serve(func(h *chainHandlers) http.Handler { return h.rpc }))
	}
	if _, ok := chains.(ChainNotifications); ok {
		s.router.Get("/chains/{id}"+SubscriptionStreamPath, cr.serve(func(h *chainHandlers) http.Handler { return h.streamHandler() }))
	}
	if s.config.EnableREST && !cr.declaredOnly {
		s.router.Handle("/chains/{id}/v1/*", cr.serve(func(h *chainHandlers) http.Handler { return h.rest }))
	}
	for _, r := range registeredRoutes() {
		if !chainRoutable(r) {
			s.logger.Warn("Route not mounted per chain: its {id} parameter clashes with the chain's",
				zap.String("method", r.Method), zap.String("pattern", r.Pattern))
			continue
		}
		key := r.Method + " " + r.Pattern
		s.router.Method(r.Method, "/chains/{id}"+r.Pattern, cr.serve(func(h *chainHandlers) http.Handler { return h.routes[key] }))
		s.logger.Info("Route registered per chain", zap.String("method", r.Method), zap.String("pattern", "/chains/{id}"+r.Pattern))
	}
	s.logger.Info("Per-chain API enabled", zap.String("path", "/chains/{id}/"))
}

// serve dispatches a request to the handler pick selects for the chain
// named in the path.
func (cr *chainRoutes) serve(pick func(*chainHandlers) http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		h, status := cr.lookup(id)
		if h == nil {
			msg := "chain not found"
			if status == http.StatusServiceUnavailable {
				msg = "chain is not running"
			}
			writeJSONError(w, status, msg)
			return
		}
		if h.queryReader != nil {
			r = r.WithContext(h.queryReader.Context(r.Context()))
		}
		pick(h).ServeHTTP(w, r)
	}
}

// lookup returns the chain's handlers, or the HTTP status to answer with:
// 404 for an unknown chain, 503 for a chain that is not running.
func (cr *chainRoutes) lookup(id string) (*chainHandlers, int) {
	store, bus, ok := cr.chains.ChainStore(id)
	if !ok || store == nil {
		for _, info := range cr.chains.ListChains() {
			if info.ID == id {
				return nil, http.StatusServiceUnavailable
			}
		}
		return nil, http.StatusNotFound
	}
	cr.mu.Lock()
	defer cr.mu.Unlock()
	old, ok := cr.handlers[id]
	if ok && old.store == store {
		return old, http.StatusOK
	}
	if ok {
		old.stop() // the chain restarted with a new store
	}
	logger := cr.logger.With(zap.String("chain", id))
	var lease port.QueryReaderLease
	if cr.reserveReaders {
		if reserver, ok := store.(port.QueryReaderReserver); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			var err error
			lease, err = reserver.ReserveQueryReader(ctx)
			cancel()
			if err != nil {
				logger.Error("failed to reserve chain API reader", zap.Error(err))
				return nil, http.StatusServiceUnavailable
			}
		}
	}
	ready := false
	defer func() {
		if !ready && lease != nil {
			lease.Close()
		}
	}()

	outbox := cr.streamOutbox(store)
	opts := &graphql.HandlerOptions{Limits: cr.limits, ExtensionsOnly: cr.declaredOnly}
	if outbox != nil {
		opts.Stream = outbox
	}
	var (
		notifier notifications.Service
		streams  *notifications.Streams
	)
	if cn, ok := cr.chains.(ChainNotifications); ok {
		if svc, st, ok := cn.ChainNotifications(id); ok {
			notifier, streams = svc, st
			opts.NotificationService = svc
		}
	}
	gql, err := graphql.NewHandlerWithOptions(store, logger, opts)
	if err != nil {
		logger.Error("failed to create GraphQL handler", zap.Error(err))
		return nil, http.StatusInternalServerError
	}
	sub := graphql.NewSubscriptionServer(bus, logger, cr.keepAlive)
	sub.SetDirect(cr.direct)
	sub.SetCheckOrigin(cr.origins.CheckWebSocketOrigin)
	sub.SetLimits(cr.subLimit, cr.maxSubscriptions)
	if outbox != nil {
		sub.SetOutbox(outbox)
	}
	restHandler := rest.NewHandler(gql)
	restHandler.SetMaxOffset(cr.limits.MaxOffset)
	h := &chainHandlers{
		store:       store,
		queryReader: lease,
		graphql:     gql,
		sub:         sub.Handler(),
		subServer:   sub,
		rpc:         jsonrpc.NewServer(store, logger),
		rest:        restHandler,
		routes:      map[string]http.Handler{},
	}
	h.rpc.SetMaxFiltersPerClient(cr.maxFiltersPerClient)
	h.rpc.SetMaxOffset(cr.limits.MaxOffset)
	if notifier != nil {
		h.rpc.SetNotificationService(notifier)
	}
	if streams != nil {
		h.streams = newSubscriptionStreams(streams, cr.origins.CheckWebSocketOrigin, logger)
	}
	for _, r := range registeredRoutes() {
		if chainRoutable(r) {
			h.routes[r.Method+" "+r.Pattern] = readRouteOver(r, store, logger)
		}
	}
	cr.handlers[id] = h
	ready = true
	return h, http.StatusOK
}

// close stops the background work of every chain's handlers.
func (cr *chainRoutes) close() {
	cr.mu.Lock()
	defer cr.mu.Unlock()
	for id, h := range cr.handlers {
		h.stop()
		delete(cr.handlers, id)
	}
}

// chainResponse is one chain of GET /chains. Its fields are the whole
// response: a chain configuration or status field is served only when it
// is copied here (chainResponseOf).
type chainResponse struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	ChainID     uint64                 `json:"chainId"`
	RPCEndpoint string                 `json:"rpcEndpoint"`
	WSEndpoint  string                 `json:"wsEndpoint,omitempty"`
	AdapterType string                 `json:"adapterType"`
	Status      multichain.ChainStatus `json:"status"`
	StartHeight uint64                 `json:"startHeight"`
	CreatedAt   time.Time              `json:"createdAt"`
	StartedAt   *time.Time             `json:"startedAt,omitempty"`
}

// chainResponseOf returns the served form of a chain. Node URLs keep only
// their scheme and host: their user information, path and query often
// carry credentials (many providers put the API key in the path or the
// query).
func chainResponseOf(info *multichain.ChainInfo) chainResponse {
	return chainResponse{
		ID:          info.ID,
		Name:        info.Name,
		ChainID:     info.ChainID,
		RPCEndpoint: redactURL(info.RPCEndpoint),
		WSEndpoint:  redactURL(info.WSEndpoint),
		AdapterType: info.AdapterType,
		Status:      info.Status,
		StartHeight: info.StartHeight,
		CreatedAt:   info.CreatedAt,
		StartedAt:   info.StartedAt,
	}
}

// list answers GET /chains with the registered chains.
func (cr *chainRoutes) list(w http.ResponseWriter, _ *http.Request) {
	infos := cr.chains.ListChains()
	out := make([]chainResponse, len(infos))
	for i, info := range infos {
		out[i] = chainResponseOf(info)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// redactURL returns the scheme and host (with port) of a node URL, "" when
// it has none.
func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	if r := urlredact.URL(raw); r != urlredact.Placeholder {
		return r
	}
	return ""
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
