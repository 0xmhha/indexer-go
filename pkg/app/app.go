// Package app is the indexer engine: wiring of storage, fetcher, features
// and API, and the lifecycle of one run. It links in the standard features
// and chain profiles. Start runs it with a validated configuration; the
// command line (cmd/cli) builds that configuration and calls Start.
package app

import (
	"math/big"

	_ "github.com/0xmhha/indexer-go/internal/api/indexing"
	"github.com/0xmhha/indexer-go/internal/client"
	"github.com/0xmhha/indexer-go/internal/config"
	_ "github.com/0xmhha/indexer-go/internal/features/address" // address.index feature
	_ "github.com/0xmhha/indexer-go/internal/features/agg/api" // agg.candles, agg.timeseries and their GraphQL
	_ "github.com/0xmhha/indexer-go/internal/features/balance" // balance.native feature
	_ "github.com/0xmhha/indexer-go/internal/features/dex/api" // dex.pools, dex.trades, dex.orderbook and their GraphQL
	_ "github.com/0xmhha/indexer-go/internal/features/token"   // token.transfers feature
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/source/era"
	"github.com/0xmhha/indexer-go/internal/source/nodefeed"
	"github.com/0xmhha/indexer-go/internal/source/replay"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/api"
	"github.com/0xmhha/indexer-go/pkg/chains"
	_ "github.com/0xmhha/indexer-go/pkg/chains/evm" // generic EVM chain profile
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	_ "github.com/0xmhha/indexer-go/pkg/features/records/api" // records (declared tables) and its GraphQL
	"github.com/0xmhha/indexer-go/pkg/fetch"
	sourcerpc "github.com/0xmhha/indexer-go/pkg/source/rpc"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"go.uber.org/zap"
)

// App encapsulates all application components and lifecycle
type App struct {
	executionFeed executionService
	config        *config.Config
	logger        *zap.Logger
	client        *client.Client
	// profile is the chain profile selected by --adapter or detected (nil if
	// detection failed, see profileErr); profileSrc reads blocks with it.
	profile    chains.Profile
	profileSrc *sourcerpc.Source
	profileErr error
	features   *feature.Pipeline // enabled features, in execution order
	storage    storage.Storage
	eventBus   *events.EventBus
	fetcher    *fetch.Fetcher
	apiServer  *api.Server
	rpcProxy   *rpcproxy.Proxy

	// chainID is the node's chain id, read by the connection step (nil
	// before it).
	chainID *big.Int

	// RPC archive (internal/source/replay): a local endpoint that records calls to
	// the node or replays a recorded archive.
	rpcEndpoint *replay.Endpoint
	rpcReplay   *replay.Server
	// eraSource serves history from era1 archives (source.era_dir).
	eraSource   *era.Source
	nodeFeed    *nodefeed.Source
	managedFeed *managedFeed

	// multichain runs the chains of multichain mode (nil otherwise).
	multichain *multiChainSupervisor

	// Notification system
	notificationService notifications.Service

	// Contract verification
	contractVerifier verifier.Verifier

	// apiNode feeds the event bus of an API process from the change stream
	// (node.role api, role.go); nil when the process has no change stream.
	apiNode *apiNodeRuntime
	// services are the running feature services (dex.orderbook).
	services serviceSet
	// tables are the declared tables the APIs serve (initRecords); nil when
	// the records feature is off.
	tables *records.Tables

	// ops watches the process's capacity and statistics and halts Run.
	ops operations

	// build identifies the running binary in /version.
	build BuildInfo

	// Runtime flags
	enableGapMode    bool
	forceAdapterType string
	// checkChain refuses a node the binary is not built for (nil: any).
	checkChain ChainCheck
	// bootstrapTrace receives the name of each bootstrap step as it starts
	// (StartOptions.bootstrapTrace; nil: no tracing).
	bootstrapTrace func(step string)

	// shutdown closes the App's resources (Shutdown, closeAfterFailedStart)
	// and holds the handles only closing needs.
	shutdown shutdownCoordinator
}

// NewApp creates and initializes a new application instance
func NewApp(cfg *config.Config, log *zap.Logger, enableGapMode bool, forceAdapterType string) (*App, error) {
	return newApp(cfg, log, StartOptions{GapRecovery: enableGapMode, Adapter: forceAdapterType})
}
