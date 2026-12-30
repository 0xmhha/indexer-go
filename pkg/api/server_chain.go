package api

import (
	"net/http"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/etherscan"
	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
)

// openRPCPath is where the document describing the JSON-RPC methods is
// served, at the root and under /chains/{id}; it follows /rpc.
const openRPCPath = "/openrpc.json"

// chainSpec returns what every chain's handlers take from this server's
// configuration.
func (s *Server) chainSpec() chainSpec {
	return chainSpec{
		declaredOnly: s.config.DeclaredOnly,
		streamResume: s.config.StreamResume,
		direct:       s.config.DirectSubscriptions,
		keepAlive:    s.config.EnableWebSocketKeepAlive,
		limits: graphql.Limits{
			MaxDepth:         s.config.GraphQLMaxDepth,
			MaxComplexity:    s.config.GraphQLMaxComplexity,
			MaxOffset:        s.config.maxOffset(),
			MaxExecutionTime: s.config.GraphQLMaxExecutionTime,
		},
		origins:             s.origins,
		subLimit:            s.subLimit,
		maxSubscriptions:    s.config.GraphQLMaxSubscriptionsPerConnection,
		catchUpReads:        s.config.SubscriptionMaxCatchUpReads,
		initTimeout:         s.config.SubscriptionInitTimeout,
		maxFiltersPerClient: s.config.JSONRPCMaxFiltersPerClient,
		jsonRPCMaxTime:      s.config.JSONRPCMaxExecutionTime,
		clientVersion:       s.build.Version,
	}
}

// rootSpec is the spec of the single-chain server's own chain, served at the
// root. Its bus is set later (SetEventBus).
func (s *Server) rootSpec() chainSpec {
	spec := s.chainSpec()
	spec.store, spec.logger = s.storage, s.logger
	spec.statistics = s.config.statisticGate()
	spec.rpcProxy = s.rpcProxy
	spec.chainID = s.chain.ChainID
	spec.notifier, spec.streams = s.notificationService, s.notificationStreams
	spec.services = s.services
	spec.graphQL = s.config.EnableGraphQL
	spec.jsonRPC = s.config.EnableJSONRPC && !spec.declaredOnly
	spec.rest = s.config.EnableREST && !spec.declaredOnly
	return spec
}

// mountRootChain builds the server's own chain and mounts it at the root. A
// GraphQL handler that cannot be built leaves its routes out; the server
// still starts.
func (s *Server) mountRootChain() {
	// One service for GraphQL and the Etherscan API, so they share the limits.
	s.verification = verification.New(s.storage, s.verifier, verification.Options{})
	spec := s.rootSpec()
	s.statistics = spec.statistics
	spec.verification, spec.verificationTimeout = s.verification, s.verificationTimeout
	var gql *graphql.Handler
	if spec.graphQL {
		s.logger.Info("GraphQL API enabled", zap.String("path", s.config.GraphQLPath))
		var err error
		if gql, err = spec.newGraphQL(); err != nil {
			s.logger.Error("failed to create GraphQL handler", zap.Error(err))
		}
	}
	s.api = spec.build(gql)
	s.schemaHash = schemaHash(gql, s.logger)

	s.mountRootGraphQL()
	if s.api.streams != nil {
		s.router.Get(SubscriptionStreamPath, s.api.streams.ServeHTTP)
		s.logger.Info("Notification stream endpoint registered", zap.String("path", SubscriptionStreamPath))
	}
	s.mountRoutes(s.api.routes)

	if spec.declaredOnly {
		s.logger.Info("Declared data only: no explorer, REST, JSON-RPC or Etherscan API")
		return
	}
	s.mountRootQueryAPIs()
	s.mountEtherscan()
}

func (s *Server) mountRootGraphQL() {
	if s.api.graphql != nil {
		s.router.Handle(s.config.GraphQLPath, s.api.graphql)
		s.router.Get(s.config.GraphQLPlaygroundPath, s.api.graphql.PlaygroundHandlerAt(s.config.GraphQLPath))
		s.logger.Info("GraphQL playground enabled", zap.String("path", s.config.GraphQLPlaygroundPath))
	}
	if s.api.sub != nil {
		s.router.Get(graphqlWSPath, s.api.sub.Handler())
		s.logger.Info("GraphQL subscriptions endpoint registered",
			zap.String("path", graphqlWSPath),
			zap.Bool("keep_alive", s.config.EnableWebSocketKeepAlive))
	}
}

// mountRootQueryAPIs mounts REST (the most polled paths, over the GraphQL
// resolvers) and JSON-RPC.
func (s *Server) mountRootQueryAPIs() {
	if s.api.rest != nil {
		restPath := s.config.restPath()
		s.router.Handle(restPath+"/*", s.api.rest)
		s.logger.Info("REST API enabled", zap.String("path", restPath))
	}
	if s.api.rpc != nil {
		path := s.config.jsonRPCPath()
		s.logger.Info("JSON-RPC API enabled", zap.String("path", path))
		if s.notificationService != nil {
			s.logger.Info("Notification service configured for JSON-RPC")
		}
		rpc := s.api.rpc
		mountJSONRPC(s.router, path, openRPCPath, func(pick func(*jsonrpc.Server) http.Handler) http.HandlerFunc {
			return pick(rpc).ServeHTTP
		})
	}
}

// mountEtherscan mounts the Etherscan-compatible API (for Forge
// verification), which only the single-chain server has.
func (s *Server) mountEtherscan() {
	s.etherscan = etherscan.NewHandlerWithService(s.storage, s.verification, s.logger)
	s.router.Get(etherscanPath, s.etherscan.ServeHTTP)
	s.router.Post(etherscanPath, s.etherscan.ServeHTTP)
	s.logger.Info("Etherscan-compatible API enabled", zap.String("path", etherscanPath))
}

// RootStatisticGate returns the gate the statistic queries of the server's own
// chain pass; nil without a limit.
func (s *Server) RootStatisticGate() *apimiddleware.StatisticGate { return s.statistics }
