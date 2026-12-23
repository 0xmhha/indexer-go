package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/urlredact"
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

const (
	// chainGraphQLSuffix is where a chain's GraphQL API is under
	// /chains/{id}; its playground names the same path.
	chainGraphQLSuffix = "/graphql"

	// The error bodies of the chain routes. They say what the client can
	// know; the cause of a failed build is only logged.
	chainNotFoundMessage    = "chain not found"
	chainNotRunningMessage  = "chain is not running"
	chainUnavailableMessage = "chain API is unavailable"
)

// chainRoutes serves every chain's API under /chains/{id}/: graphql,
// graphql/ws (subscriptions), playground, rpc and openrpc.json. The handlers of a chain
// are built from its store when first requested and rebuilt when the chain
// restarts with a new store.
type chainRoutes struct {
	chains         ChainStores
	logger         *zap.Logger
	reserveReaders bool
	// spec is what the server's configuration gives every chain; each build
	// adds the chain's own store, bus, logger and notifications. The custom
	// paths and the RPC proxy do not apply to chains.
	spec chainSpec

	mu       sync.Mutex
	handlers map[string]*chainHandlers
	closed   bool // no handlers are built any more: nothing would close them
}

// chainHandlers are one chain's API handlers over one store.
type chainHandlers struct {
	*chainAPI
	id          string
	store       port.QueryStore
	queryReader port.QueryReaderLease
}

// stop ends the handlers' background work and releases their reader.
func (h *chainHandlers) stop() {
	h.Close()
	if h.queryReader != nil {
		h.queryReader.Close()
	}
}

func (s *Server) mountChainRoutes(chains ChainStores) {
	spec := s.chainSpec()
	// REST reuses the chain's GraphQL handler, so GraphQL is built whatever
	// is mounted.
	spec.underID, spec.graphQL = true, true
	spec.jsonRPC, spec.rest = !spec.declaredOnly, !spec.declaredOnly
	cr := &chainRoutes{
		chains:         chains,
		logger:         s.logger,
		reserveReaders: s.config.ReserveQueryReader,
		spec:           spec,
		handlers:       map[string]*chainHandlers{},
	}
	s.chainRoutes = cr
	s.router.Get("/chains", cr.list)
	if s.config.EnableGraphQL {
		s.router.Handle("/chains/{id}"+chainGraphQLSuffix, cr.serve(func(h *chainHandlers) http.Handler { return h.graphql }))
		s.router.Get("/chains/{id}/graphql/ws", cr.serve(func(h *chainHandlers) http.Handler { return h.sub.Handler() }))
		s.router.Get("/chains/{id}/playground", cr.serve(func(h *chainHandlers) http.Handler {
			return h.graphql.PlaygroundHandlerAt("/chains/" + url.PathEscape(h.id) + chainGraphQLSuffix)
		}))
	}
	if s.config.EnableJSONRPC && !spec.declaredOnly {
		s.router.Post("/chains/{id}/rpc", cr.serve(func(h *chainHandlers) http.Handler { return h.rpc }))
		s.router.Get("/chains/{id}"+openRPCPath, cr.serve(func(h *chainHandlers) http.Handler {
			return http.HandlerFunc(h.rpc.ServeOpenRPC)
		}))
	}
	if _, ok := chains.(ChainNotifications); ok {
		s.router.Get("/chains/{id}"+SubscriptionStreamPath, cr.serve(func(h *chainHandlers) http.Handler { return h.streamHandler() }))
	}
	if s.config.EnableREST && !spec.declaredOnly {
		s.router.Handle("/chains/{id}/v1/*", cr.serve(func(h *chainHandlers) http.Handler { return h.rest }))
	}
	for _, r := range registeredRoutes() {
		if !chainRoutable(r) {
			s.logger.Warn("Route not mounted per chain: its {id} parameter clashes with the chain's",
				zap.String("method", r.Method), zap.String("pattern", r.Pattern))
			continue
		}
		key := r.key()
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
			writeJSONError(w, status, chainErrorMessage(status))
			return
		}
		if h.queryReader != nil {
			r = r.WithContext(h.queryReader.Context(r.Context()))
		}
		pick(h).ServeHTTP(w, r)
	}
}

// chainErrorMessage is the error body for a status lookup returns.
func chainErrorMessage(status int) string {
	switch status {
	case http.StatusNotFound:
		return chainNotFoundMessage
	case http.StatusServiceUnavailable:
		return chainNotRunningMessage
	default:
		return chainUnavailableMessage
	}
}

// lookup returns the chain's handlers, or the HTTP status to answer with:
// 404 for an unknown chain, 503 for a chain that is not running or whose
// reader cannot be reserved and once the server stopped, 500 when its
// handlers cannot be built.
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
	if cr.closed {
		return nil, http.StatusServiceUnavailable
	}
	old, ok := cr.handlers[id]
	if ok && old.store == store {
		return old, http.StatusOK
	}
	if ok {
		// The chain restarted with a new store. The old handlers leave the
		// cache before the rebuild, so that a failed or panicking one cannot
		// leave closed handlers to be served.
		delete(cr.handlers, id)
		old.stop()
	}
	h, status := cr.open(id, store, bus)
	if h != nil {
		cr.handlers[id] = h
	}
	return h, status
}

// open reserves the chain's reader and builds its handlers over store, or
// returns the HTTP status to answer with.
func (cr *chainRoutes) open(id string, store port.QueryStore, bus *events.EventBus) (*chainHandlers, int) {
	spec := cr.spec
	spec.store, spec.bus = store, bus
	spec.logger = cr.logger.With(zap.String("chain", id))
	var lease port.QueryReaderLease
	if cr.reserveReaders {
		var err error
		if lease, err = reserveQueryReader(store); err != nil {
			spec.logger.Error("failed to reserve chain API reader", zap.Error(err))
			return nil, http.StatusServiceUnavailable
		}
	}
	ready := false
	defer func() {
		if !ready && lease != nil {
			lease.Close()
		}
	}()

	if cn, ok := cr.chains.(ChainNotifications); ok {
		if svc, streams, ok := cn.ChainNotifications(id); ok {
			spec.notifier, spec.streams = svc, streams
		}
	}
	gql, err := spec.newGraphQL()
	if err != nil {
		spec.logger.Error("failed to create GraphQL handler", zap.Error(err))
		return nil, http.StatusInternalServerError
	}
	h := &chainHandlers{chainAPI: spec.build(gql), id: id, store: store, queryReader: lease}
	ready = true
	return h, http.StatusOK
}

// close stops the background work of every chain's handlers. Requests are
// answered with 503 from then on.
func (cr *chainRoutes) close() {
	cr.mu.Lock()
	defer cr.mu.Unlock()
	cr.closed = true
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
