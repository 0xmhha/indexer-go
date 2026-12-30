package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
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

// ChainServices is implemented by ChainStores whose chains run feature
// services: each chain's GraphQL API finds that chain's.
type ChainServices interface {
	// ChainServices returns the lookup of a running chain's services.
	ChainServices(id string) (func(name string) feature.Service, bool)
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

	// chainBuildRetryAfter is how long a failed build of a chain's handlers
	// answers that chain's requests before it is tried again, so that a
	// chain that cannot be built is not rebuilt for every request.
	chainBuildRetryAfter = time.Second
)

// chainRoutes serves every chain's API under /chains/{id}/: graphql,
// graphql/ws (subscriptions), playground, rpc (and rpc/v1, rpc/v2,
// rpc/v2/openrpc.json), openrpc.json and version. The handlers of a chain
// are built from its store when first requested and rebuilt when the chain
// restarts with a new store. A chain is built by one request at a time,
// without holding up the other chains.
type chainRoutes struct {
	chains         ChainStores
	logger         *zap.Logger
	reserveReaders bool
	// spec is what the server's configuration gives every chain; each build
	// adds the chain's own store, bus, logger and notifications. The custom
	// paths and the RPC proxy do not apply to chains.
	spec chainSpec
	now  func() time.Time // times how long a failed build is kept
	// statisticGate makes the gate of one chain's statistic queries.
	statisticGate func() *apimiddleware.StatisticGate
	// version builds a chain's /version; hashSchema says the chain's GraphQL
	// is served, so that the answer names its schema.
	version    func(ChainDescription, string) http.HandlerFunc
	hashSchema bool

	// mu guards the fields below and the slots. Requests never hold it while
	// handlers are built or stopped; close does stop the cached ones under
	// it, when no request is to be served any more.
	mu     sync.Mutex
	slots  map[string]*chainSlot
	closed bool           // no handlers are built any more: nothing would close them
	builds sync.WaitGroup // builds in progress, which close waits for
}

// chainSlot is what is kept of one chain.
type chainSlot struct {
	handlers *chainHandlers // nil when none are built
	building *chainBuild    // nil when no request is building
	failure  chainFailure
}

// chainBuild is one build in progress, which other requests of its chain
// wait for.
type chainBuild struct {
	store port.QueryStore
	done  chan struct{} // closed when the build ends
	// status is the answer of a failed build and zero otherwise. It is set
	// before done is closed.
	status int
}

// chainFailure is the answer of the last build over store, until a time.
type chainFailure struct {
	store  port.QueryStore
	status int
	until  time.Time
}

// chainHandlers are one chain's API handlers over one store.
type chainHandlers struct {
	*chainAPI
	id          string
	store       port.QueryStore
	queryReader port.QueryReaderLease
	version     http.Handler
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
		now:            time.Now,
		slots:          map[string]*chainSlot{},
		version:        s.versionHandler,
		statisticGate:  s.config.statisticGate,
		hashSchema:     s.config.EnableGraphQL,
	}
	s.chainRoutes = cr
	s.router.Get("/chains", cr.list)
	s.router.Get("/chains/{id}"+versionPath, cr.serve(func(h *chainHandlers) http.Handler { return h.version }))
	if s.config.EnableGraphQL {
		s.router.Handle("/chains/{id}"+chainGraphQLSuffix, cr.serve(func(h *chainHandlers) http.Handler { return h.graphql }))
		s.router.Get("/chains/{id}/graphql/ws", cr.serve(func(h *chainHandlers) http.Handler { return h.sub.Handler() }))
		s.router.Get("/chains/{id}/playground", cr.serve(func(h *chainHandlers) http.Handler {
			return h.graphql.PlaygroundHandlerAt("/chains/" + url.PathEscape(h.id) + chainGraphQLSuffix)
		}))
	}
	if s.config.EnableJSONRPC && !spec.declaredOnly {
		mountJSONRPC(s.router, "/chains/{id}"+constants.DefaultJSONRPCPath, "/chains/{id}"+openRPCPath,
			func(pick func(*jsonrpc.Server) http.Handler) http.HandlerFunc {
				return cr.serve(func(h *chainHandlers) http.Handler { return pick(h.rpc) })
			})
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
		h, status := cr.lookup(r.Context(), id)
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
// handlers cannot be built. A request that finds the chain being built waits
// for that build, as long as ctx lasts.
func (cr *chainRoutes) lookup(ctx context.Context, id string) (*chainHandlers, int) {
	var waited *chainBuild
	for {
		cr.mu.Lock()
		// The store is read under the lock: a request then never replaces
		// handlers with ones of a store older than theirs.
		store, bus, ok := cr.chains.ChainStore(id)
		if !ok || store == nil {
			cr.mu.Unlock()
			return nil, cr.unserved(id)
		}
		if cr.closed {
			cr.mu.Unlock()
			return nil, http.StatusServiceUnavailable
		}
		slot := cr.slots[id]
		if slot == nil {
			slot = &chainSlot{}
			cr.slots[id] = slot
		}
		if h := slot.handlers; h != nil && h.store == store {
			cr.mu.Unlock()
			return h, http.StatusOK
		}
		// The build waited for failed: its answer is this request's too.
		if waited != nil && waited.status != 0 && waited.store == store {
			cr.mu.Unlock()
			return nil, waited.status
		}
		if b := slot.building; b != nil {
			cr.mu.Unlock()
			select {
			case <-b.done:
				waited = b
				continue
			case <-ctx.Done():
				return nil, http.StatusServiceUnavailable
			}
		}
		if f := slot.failure; f.store == store && cr.now().Before(f.until) {
			cr.mu.Unlock()
			return nil, f.status
		}
		// Handlers of an older store leave the cache before the rebuild, so
		// that a failed or panicking one cannot leave closed handlers to be
		// served.
		old := slot.handlers
		b := &chainBuild{store: store, done: make(chan struct{})}
		slot.handlers, slot.building, slot.failure = nil, b, chainFailure{}
		cr.builds.Add(1)
		cr.mu.Unlock()
		if h, status, outdated := cr.build(id, slot, b, bus, old); !outdated {
			return h, status
		}
	}
}

// unserved is the status for a chain without a store: 503 when it is
// registered, 404 otherwise.
func (cr *chainRoutes) unserved(id string) int {
	for _, info := range cr.chains.ListChains() {
		if info.ID == id {
			return http.StatusServiceUnavailable
		}
	}
	return http.StatusNotFound
}

// build stops old, builds the handlers of b and publishes them. It reports
// outdated when the chain got another store meanwhile: the caller then
// starts over. A panic goes on to the caller, leaving nothing cached and the
// chain free to be built again.
func (cr *chainRoutes) build(id string, slot *chainSlot, b *chainBuild, bus *events.EventBus,
	old *chainHandlers) (h *chainHandlers, status int, outdated bool) {
	// Deferred first, so it runs last: close returns only once what this
	// build made is stopped.
	defer cr.builds.Done()
	published := false
	defer func() {
		if !published {
			cr.mu.Lock()
			defer cr.mu.Unlock()
			slot.building = nil
			close(b.done)
		}
	}()
	if old != nil {
		old.stop()
	}
	built, status := cr.open(id, b.store, bus)
	h, status, outdated, discard := cr.publish(id, slot, b, built, status)
	published = true
	if discard != nil {
		discard.stop()
	}
	return h, status, outdated
}

// publish ends the build b with its result and wakes the waiting requests.
// Handlers that must not be served are returned as discard, for the caller
// to stop outside the lock.
func (cr *chainRoutes) publish(id string, slot *chainSlot, b *chainBuild, built *chainHandlers,
	status int) (h *chainHandlers, answer int, outdated bool, discard *chainHandlers) {
	cr.mu.Lock()
	defer cr.mu.Unlock()
	store, _, running := cr.chains.ChainStore(id)
	switch {
	case cr.closed:
		h, answer, discard = nil, http.StatusServiceUnavailable, built
	case running && store != nil && store != b.store:
		outdated, discard = true, built
	case built == nil:
		b.status, answer = status, status
		slot.failure = chainFailure{store: b.store, status: status, until: cr.now().Add(chainBuildRetryAfter)}
	default:
		slot.handlers, h, answer = built, built, status
	}
	slot.building = nil
	close(b.done)
	return h, answer, outdated, discard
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
	if cs, ok := cr.chains.(ChainServices); ok {
		spec.services, _ = cs.ChainServices(id)
	}
	var desc ChainDescription
	if cd, ok := cr.chains.(ChainDescriptions); ok {
		desc, _ = cd.ChainDescription(id)
	}
	spec.chainID = desc.ChainID
	spec.statistics = cr.statisticGate()
	gql, err := spec.newGraphQL()
	if err != nil {
		spec.logger.Error("failed to create GraphQL handler", zap.Error(err))
		return nil, http.StatusInternalServerError
	}
	var hash string
	if cr.hashSchema {
		hash = schemaHash(gql, spec.logger)
	}
	h := &chainHandlers{chainAPI: spec.build(gql), id: id, store: store, queryReader: lease,
		version: cr.version(desc, hash)}
	ready = true
	return h, http.StatusOK
}

// close stops the background work of every chain's handlers, waiting for the
// builds in progress to stop theirs. Requests are answered with 503 from
// then on.
func (cr *chainRoutes) close() {
	cr.mu.Lock()
	cr.closed = true
	for _, slot := range cr.slots {
		if slot.handlers != nil {
			slot.handlers.stop()
			slot.handlers = nil
		}
	}
	cr.mu.Unlock()
	cr.builds.Wait()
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
