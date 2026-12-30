package api

import (
	"context"
	"net/http"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/abi"
	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/api/rest"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// chainSpec is what the API handlers of one chain are built from, for the
// single-chain server and for each chain of multichain mode alike.
type chainSpec struct {
	store  port.QueryStore
	logger *zap.Logger
	// bus feeds the subscriptions; nil without one, or when it is set
	// later (Server.SetEventBus).
	bus      *events.EventBus
	notifier notifications.Service
	// streams are the chain's notification streams; nil serves none.
	streams *notifications.Streams
	// services finds the chain's running feature services; nil for none.
	services func(name string) feature.Service
	// verification serves verifyContract; only the root chain has one.
	verification        *verification.Service
	verificationTimeout time.Duration
	// rpcProxy reaches the chain's node from GraphQL; REST never uses it.
	rpcProxy *rpcproxy.Proxy
	// chainID and clientVersion are what JSON-RPC says about the chain and
	// the build.
	chainID       *uint64
	clientVersion string

	// underID says the chain is served under /chains/{id}/, where not every
	// registered route can be mounted (chainRoutable).
	underID bool
	// The APIs that get handlers. REST and JSON-RPC serve no declared-only
	// chain.
	graphQL, jsonRPC, rest bool

	declaredOnly bool
	// streamResume serves the store's outbox, if it has one.
	streamResume bool
	direct       bool
	keepAlive    bool
	limits       graphql.Limits
	origins      apimiddleware.Origins
	// subLimit is the server's, shared by every chain's subscription server.
	subLimit         *graphql.ConnectionLimit
	maxSubscriptions int
	// catchUpReads and initTimeout are of each chain's subscription server.
	catchUpReads        int
	initTimeout         time.Duration
	maxFiltersPerClient int
	// jsonRPCMaxTime is the execution time of one JSON-RPC request.
	jsonRPCMaxTime time.Duration
	// statistics is the chain's own gate of statistic queries, shared by its
	// handlers; nil for no limit.
	statistics *apimiddleware.StatisticGate
}

// chainAPI holds one chain's API handlers. A handler the spec did not ask
// for, or that could not be built, is nil.
type chainAPI struct {
	graphql *graphql.Handler
	sub     *graphql.SubscriptionServer
	streams *subscriptionStreams
	rest    http.Handler
	rpc     *jsonrpc.Server
	routes  map[string]http.Handler // registered routes by Route.key
}

// outbox returns the change stream's outbox of the chain's store when it is
// served, nil otherwise.
func (spec chainSpec) outbox() port.Outbox {
	if !spec.streamResume || spec.store == nil {
		return nil
	}
	ob, _ := spec.store.(port.Outbox)
	return ob
}

// newGraphQL builds the chain's GraphQL handler. It is apart from build
// because the two modes treat its failure differently.
func (spec chainSpec) newGraphQL() (*graphql.Handler, error) {
	opts := &graphql.HandlerOptions{
		RPCProxy:            spec.rpcProxy,
		NotificationService: spec.notifier,
		Limits:              spec.limits,
		ExtensionsOnly:      spec.declaredOnly,
		Verification:        spec.verification,
		Statistics:          spec.statistics,
		VerificationTimeout: spec.verificationTimeout,
		Services:            spec.services,
	}
	if ob := spec.outbox(); ob != nil {
		opts.Stream = ob
	}
	return graphql.NewHandlerWithOptions(spec.store, spec.logger, opts)
}

// build returns the chain's handlers around gql, the result of newGraphQL
// (nil when GraphQL is off or could not be built). A panic, as from a
// registered route's constructor, goes on to the caller after what was built
// is closed.
func (spec chainSpec) build(gql *graphql.Handler) *chainAPI {
	a := &chainAPI{graphql: gql, routes: map[string]http.Handler{}}
	built := false
	defer func() {
		if !built {
			a.Close()
		}
	}()
	if spec.graphQL {
		a.sub = spec.newSubscriptions()
		if gql != nil {
			a.sub.SetHandler(gql)
		}
	}
	if spec.streams != nil {
		a.streams = newSubscriptionStreams(spec.streams, spec.origins.CheckWebSocketOrigin, spec.logger)
	}
	for _, r := range registeredRoutes() {
		if !spec.underID || chainRoutable(r) {
			a.routes[r.key()] = readRouteOver(r, spec.store, spec.logger)
		}
	}
	if spec.rest || spec.jsonRPC {
		decoder := spec.abiDecoderOf(gql)
		if spec.rest {
			a.rest = spec.newREST(gql, decoder)
		}
		if spec.jsonRPC {
			a.rpc = spec.newJSONRPC(decoder)
		}
	}
	built = true
	return a
}

// abiDecoderOf returns the decoder the chain's handlers share, so that an ABI
// set or removed through JSON-RPC takes effect in all of them: gql's, or one
// loaded here when there is no gql. The stored ABIs are loaded once per chain.
func (spec chainSpec) abiDecoderOf(gql *graphql.Handler) *abi.Decoder {
	if gql != nil {
		return gql.ABIDecoder()
	}
	return abi.NewStoredDecoder(context.Background(), spec.store, spec.logger)
}

// newSubscriptions attaches the bus last: the engine starts with the bus, so
// direct mode never starts one and the engine starts with its outbox.
func (spec chainSpec) newSubscriptions() *graphql.SubscriptionServer {
	sub := graphql.NewSubscriptionServer(nil, spec.logger, spec.keepAlive)
	sub.SetDirect(spec.direct)
	sub.SetCheckOrigin(spec.origins.CheckWebSocketOrigin)
	sub.SetLimits(spec.subLimit, spec.maxSubscriptions)
	sub.SetCatchUpReads(spec.catchUpReads)
	sub.SetInitTimeout(spec.initTimeout)
	if ob := spec.outbox(); ob != nil {
		sub.SetOutbox(ob)
	}
	if spec.bus != nil {
		sub.SetEventBus(spec.bus)
	}
	return sub
}

// newREST serves REST over gql, or over a GraphQL handler of its own when
// there is no gql or gql reaches the node: REST must not call the node
// (address/overview would). That handler decodes with decoder too and has the
// same execution time limit; its documents are fixed, so it needs no depth or
// complexity limit. It returns nil when that handler fails.
func (spec chainSpec) newREST(gql *graphql.Handler, decoder *abi.Decoder) http.Handler {
	if gql == nil || spec.rpcProxy != nil {
		var err error
		opts := &graphql.HandlerOptions{ABIDecoder: decoder, Statistics: spec.statistics,
			Limits: graphql.Limits{MaxExecutionTime: spec.limits.MaxExecutionTime}}
		if gql, err = graphql.NewHandlerWithOptions(spec.store, spec.logger, opts); err != nil {
			spec.logger.Error("failed to create the REST API", zap.Error(err))
			return nil
		}
	}
	h := rest.NewHandler(gql).WithLogger(spec.logger)
	h.SetMaxOffset(spec.limits.MaxOffset)
	return h
}

func (spec chainSpec) newJSONRPC(decoder *abi.Decoder) *jsonrpc.Server {
	srv := jsonrpc.NewServerWithOptions(spec.store, spec.logger, jsonrpc.Options{
		ABIDecoder: decoder, ChainID: spec.chainID, ClientVersion: spec.clientVersion})
	srv.SetMaxFiltersPerClient(spec.maxFiltersPerClient)
	srv.SetMaxOffset(spec.limits.MaxOffset)
	srv.SetMaxExecutionTime(spec.jsonRPCMaxTime)
	srv.SetStatisticGate(spec.statistics)
	if spec.notifier != nil {
		srv.SetNotificationService(spec.notifier)
	}
	return srv
}

// streamHandler is the chain's notification stream, 404 without one.
func (a *chainAPI) streamHandler() http.Handler {
	if a.streams == nil {
		return http.NotFoundHandler()
	}
	return a.streams
}

// Close ends the handlers' background work and connections.
func (a *chainAPI) Close() {
	if a.sub != nil {
		a.sub.Close()
	}
	if a.rpc != nil {
		a.rpc.Close()
	}
	if a.streams != nil {
		a.streams.close()
	}
}
