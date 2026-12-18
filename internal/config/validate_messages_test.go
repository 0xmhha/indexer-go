package config

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/observeconfig"
	stateproof "github.com/0xmhha/indexer-go/pkg/chainfeed/evmstate/proof"
	"github.com/0xmhha/indexer-go/pkg/execution/ingress"
	"github.com/0xmhha/indexer-go/pkg/window"
)

// validateCase breaks one rule of a valid configuration. The cases are listed
// in the order Validate checks them, so TestValidateCheckOrder can pin that
// order: when a case and the next one are both broken, the first message wins.
//
// Cases whose breaks cannot coexist with the next case (multichain mode
// drops the RPC endpoint rule, the database driver is one switch) are listed
// in unpaired.
type validateCase struct {
	name   string
	break_ func(c *Config)
	want   string
}

var unpaired = map[string]bool{"rpc endpoint": true, "pebble cache": true, "postgres dsn": true}

func validBase() *Config {
	c := NewConfig()
	c.RPC.Endpoint = "http://127.0.0.1:8545"
	c.Database.Path = "/fake/db"
	return c
}

// execBroken starts from a valid execution-source configuration and applies
// one break.
func execBroken(change func(c *Config)) func(c *Config) {
	return func(c *Config) {
		f := executionConfigFixture()
		c.RPC.RateLimit = f.RPC.RateLimit
		c.Database.Driver = f.Database.Driver
		c.Database.Postgres = f.Database.Postgres
		c.Indexer.StatePrefetch = true
		c.Indexer.Finality = "head"
		c.Indexer.Confirmations = 0
		c.Source.Execution = f.Source.Execution
		change(c)
	}
}

func multiChain(ch ChainConfig) func(c *Config) {
	return func(c *Config) {
		c.MultiChain.Enabled = true
		c.MultiChain.Chains = []ChainConfig{ch}
	}
}

func okChain() ChainConfig {
	return ChainConfig{ID: "c1", RPCEndpoint: "http://127.0.0.1:1"}
}

func chainWith(change func(ch *ChainConfig)) func(c *Config) {
	ch := okChain()
	change(&ch)
	return multiChain(ch)
}

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

var validateCases = []validateCase{
	// validateExecution
	{"execution proofs", execBroken(func(c *Config) {
		c.Source.Execution.RequiredStateProofs = &stateProofEmpty
	}), "source.execution.required_state_proofs: " + errProof()},
	{"execution socket", execBroken(func(c *Config) { c.Source.Execution.Socket = "relative.sock" }),
		"source.execution.socket must be an absolute private Unix socket path"},
	{"execution pool", execBroken(func(c *Config) { c.Database.Postgres.MaxConns = 2 }),
		"source.execution requires PostgreSQL max_conns=4"},
	{"execution rate", execBroken(func(c *Config) { c.RPC.RateLimit = 6 }),
		"source.execution requires shared rpc.rate_limit=5"},
	{"execution rpc", execBroken(func(c *Config) { c.RPC.RecordDir = "/fake/record" }),
		"source.execution requires live HTTP(S) canonical RPC without replay or recording"},
	{"execution anchor", execBroken(func(c *Config) { c.Source.Execution.AnchorHash = "" }),
		"source.execution requires the explicit original anchor height/hash/root"},
	{"execution bounds", execBroken(func(c *Config) { c.Source.Execution.Timeout = 2 * time.Hour }),
		"source.execution queue or timeout exceeds supported bounds"},
	{"execution exclusive", execBroken(func(c *Config) { c.Source.EraDir = "/fake/era" }),
		"source.execution requires exclusive single-chain full ingest without another block source"},
	{"execution prefetch", execBroken(func(c *Config) { c.Indexer.StatePrefetch = false }),
		"source.execution requires indexer.state_prefetch"},
	{"execution finality", execBroken(func(c *Config) { c.Indexer.Finality = "finalized" }),
		"source.execution supports head canonical publication; finality/confirmations must not be silently ignored"},
	{"execution ingress", execBroken(func(c *Config) { c.Source.Execution.Ingress = &ingress.Config{} }),
		"source.execution.ingress: ingress: unsupported module \"\""},

	// window storage and operations
	{"window storage", func(c *Config) { c.WindowStorage = window.Layout{Volumes: map[string]window.VolumeSpec{"v": {}}} },
		"window_storage: window: volumes/windows required within limits"},
	{"operations halt file", func(c *Config) { c.Operations.HaltFile = "relative/halt.json" },
		"operations.halt_file must be absolute"},
	{"observation pool", func(c *Config) {
		obs := observationEnabled
		c.Operations.Observation = &obs
	}, "operations.observation requires PostgreSQL max_conns=4"},

	// source and rpc
	{"node feed socket", func(c *Config) { c.Source.NodeFeedSocket = "relative.sock" },
		"source.node_feed_socket requires an absolute path, full mode, acquisition_queue, state_prefetch and no era archive"},
	{"rpc endpoint", func(c *Config) { c.RPC.Endpoint = "" }, "RPC endpoint is required"},

	// validateMultiChain
	{"chain queue limits", chainWith(func(ch *ChainConfig) { n := -1; ch.QueueBlocks = &n }),
		"multichain.chains[0]: invalid acquisition queue limits"},
	{"chain acquisition queue", chainWith(func(ch *ChainConfig) { ch.AcquisitionQueue = yes() }),
		"multichain.chains[0]: acquisition_queue requires state_prefetch"},
	{"chain node feed", chainWith(func(ch *ChainConfig) { ch.NodeFeedSocket = "relative.sock" }),
		"multichain.chains[0]: node_feed_socket requires an absolute path, full mode, acquisition_queue and state_prefetch"},
	{"chain id", chainWith(func(ch *ChainConfig) { ch.ID = "bad/id" }),
		`multichain.chains[0]: invalid id "bad/id": use letters, digits, '.', '_' and '-', starting with a letter or digit`},
	{"chain duplicate", func(c *Config) {
		c.MultiChain.Enabled = true
		c.MultiChain.Chains = []ChainConfig{okChain(), okChain()}
	}, `multichain.chains[1]: duplicate id "c1"`},
	{"chain rpc", chainWith(func(ch *ChainConfig) { ch.RPCEndpoint = "ftp://rpc.test" }),
		`multichain.chains[0] (c1): rpc_endpoint "ftp://rpc.test" is not an HTTP(S) URL`},
	{"chain ws", chainWith(func(ch *ChainConfig) { ch.WSEndpoint = "http://ws.test" }),
		`multichain.chains[0] (c1): ws_endpoint "http://ws.test" is not a WebSocket URL`},
	{"chain fallback", chainWith(func(ch *ChainConfig) { ch.FallbackEndpoints = []string{"ftp://fb.test"} }),
		`multichain.chains[0] (c1): fallback_endpoints: "ftp://fb.test" is not an HTTP(S) URL`},

	// rpc
	{"rpc rate", func(c *Config) { c.RPC.RateLimit = -1 }, "rpc.rate_limit must not be negative"},
	{"rpc fallback", func(c *Config) { c.RPC.FallbackEndpoints = []string{"ftp://fb.test"} },
		`rpc.fallback_endpoints: "ftp://fb.test" is not an HTTP(S) URL`},
	{"rpc ws", func(c *Config) { c.RPC.WSEndpoint = "http://ws.test" },
		`rpc.ws_endpoint: "http://ws.test" is not a WebSocket URL`},
	{"rpc timeout", func(c *Config) { c.RPC.Timeout = 0 }, "RPC timeout must be positive"},

	// indexer: removed paths, finality, mode
	{"atomic block", func(c *Config) { c.Indexer.AtomicBlock = no() },
		"indexer.atomic_block: false and indexer.profile_source: false select ingest paths removed after v0.1.0; remove these settings (or run v0.1.0)"},
	{"profile source", func(c *Config) { c.Indexer.ProfileSource = no() },
		"indexer.atomic_block: false and indexer.profile_source: false select ingest paths removed after v0.1.0; remove these settings (or run v0.1.0)"},
	{"confirmations", func(c *Config) { c.Indexer.Finality = "confirmations" },
		"indexer.finality confirmations requires indexer.confirmations > 0"},
	{"finality", func(c *Config) { c.Indexer.Finality = "safe" },
		`invalid indexer.finality "safe", must be one of: head, confirmations, finalized`},
	{"mode", func(c *Config) { c.Indexer.Mode = "partial" },
		`invalid indexer.mode "partial", must be one of: full, declared`},

	// database
	{"pebble path", func(c *Config) { c.Database.Path = "" }, "database path is required"},
	{"pebble cache", func(c *Config) { c.Database.CacheMB = -1 }, "database.cache_mb cannot be negative"},
	{"postgres dsn", func(c *Config) { c.Database.Driver = DriverPostgres },
		"database.postgres.dsn is required with database.driver postgres"},
	{"postgres conns", func(c *Config) {
		c.Database.Driver = DriverPostgres
		c.Database.Postgres.DSN = "postgres://fake@db.test/fake"
		c.Database.Postgres.MaxConns = -1
	}, "database.postgres.max_conns cannot be negative"},
	{"driver", func(c *Config) { c.Database.Driver = "sqlite" },
		`invalid database.driver "sqlite", must be one of: pebble, postgres`},

	// APIConfig.validate
	{"api key label", func(c *Config) { c.API.Keys = map[string]string{"": strings.Repeat("k", 24)} },
		"api.keys: a key has no label"},
	{"api key short", func(c *Config) { c.API.Keys = map[string]string{"alice": "short"} },
		`api.keys: the key of "alice" is shorter than 24 characters`},
	{"api key duplicate", func(c *Config) {
		c.API.Keys = map[string]string{"alice": strings.Repeat("k", 24), "bob": strings.Repeat("k", 24)}
	}, ""}, // map order decides which label is named; checked separately
	{"api key auth", func(c *Config) { c.API.EnableKeyAuth = true }, "api.enable_api_key_auth needs api.keys"},
	{"api key scope label", func(c *Config) { c.API.KeyScopes = map[string][]string{"ghost": {"read"}} },
		`api.key_scopes: "ghost" has no key in api.keys`},
	{"api key scope name", func(c *Config) {
		c.API.Keys = map[string]string{"alice": strings.Repeat("k", 24)}
		c.API.KeyScopes = map[string][]string{"alice": {"nonsense"}}
	}, ""}, // text comes from middleware.ParseScopes; checked separately
	{"api proxies", func(c *Config) { c.API.TrustedProxies = []string{"not-an-ip"} },
		`api.trusted_proxies: "not-an-ip" is neither an IP address nor a CIDR range`},
	{"api rate limit", func(c *Config) { c.API.RateLimit.Burst = 0 },
		"api.rate_limit.per_second and burst must be positive (or set api.rate_limit.enabled: false)"},
	{"api graphql", func(c *Config) { c.API.GraphQL.MaxDepth = -1 },
		"api.graphql.max_depth and max_complexity cannot be negative (0 turns a bound off)"},
	{"api jsonrpc filters", func(c *Config) { c.API.JSONRPC.MaxFiltersPerClient = 0 },
		"api.jsonrpc.max_filters_per_client must be positive"},
	{"api max offset", func(c *Config) { c.API.MaxOffset = 0 },
		"api.max_offset must be positive (got 0); the default is 10000"},

	// notifications
	{"notifications settings", func(c *Config) { c.Notifications.MaxSettingsPerOwner = -1 },
		"notifications.max_settings_per_owner cannot be negative (0 removes the limit)"},
	{"notifications streams", func(c *Config) { c.Notifications.MaxStreamsPerOwner = -1 },
		"notifications.max_streams_per_owner cannot be negative"},
	{"notifications rate", func(c *Config) { c.Notifications.DestinationBurst = -1 },
		"notifications.destination_rate_limit and destination_burst cannot be negative (a rate of 0 removes the cap)"},

	// log
	{"log level", func(c *Config) { c.Log.Level = "trace" },
		`invalid log level "trace", must be one of: debug, info, warn, error`},
	{"log format", func(c *Config) { c.Log.Format = "xml" },
		`invalid log format "xml", must be one of: json, console`},

	// indexer limits
	{"queue limits", func(c *Config) { c.Indexer.QueueBlocks = 65537 }, "invalid acquisition queue limits"},
	{"acquisition queue", func(c *Config) { c.Indexer.AcquisitionQueue = true }, "acquisition_queue requires state_prefetch"},
	{"state batch", func(c *Config) { c.Indexer.StateBatchSize = 65 },
		"state_batch_size must be between 1 and 64 (0 defaults to 1)"},
	{"state workers", func(c *Config) { c.Indexer.StateWorkers = -1 }, "state worker count must be positive"},
	{"state max bytes", func(c *Config) { c.Indexer.StateMaxBytes = -1 }, "state_max_bytes must be positive"},
	{"workers", func(c *Config) { c.Indexer.Workers = 0 }, "worker count must be positive"},
	{"chunk size", func(c *Config) { c.Indexer.ChunkSize = 0 }, "chunk size must be positive"},

	// event bus
	{"eventbus type", func(c *Config) { c.EventBus.Type = "nats" },
		`invalid eventbus type "nats", must be one of: local, redis, kafka, hybrid`},
	{"eventbus publish", func(c *Config) { c.EventBus.PublishBufferSize = 0 },
		"eventbus publish buffer size must be positive"},
	{"eventbus history", func(c *Config) { c.EventBus.HistorySize = -1 },
		"eventbus history size cannot be negative"},

	// node role
	{"role api pebble", func(c *Config) { c.Node.Role = RoleAPI },
		"node.role api needs database.driver postgres: the indexing process holds a Pebble database alone"},
	{"role invalid", func(c *Config) { c.Node.Role = "worker" },
		`invalid node role "worker", must be one of: all, ingest, api`},
	{"role multichain", func(c *Config) {
		multiChain(okChain())(c)
		c.Node.Role = RoleIngest
	}, "node.role ingest is not supported in multi-chain mode yet; use all"},
}

func TestValidateBaseIsValid(t *testing.T) {
	require.NoError(t, validBase().Validate())
	require.NoError(t, executionConfigFixture().Validate())
}

// TestValidateMessages pins the exact error text of every Validate path.
func TestValidateMessages(t *testing.T) {
	for _, tc := range validateCases {
		if tc.want == "" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			c := validBase()
			tc.break_(c)
			err := c.Validate()
			require.Error(t, err)
			require.Equal(t, tc.want, err.Error())
		})
	}
}

// TestValidateMessagesComputed covers the paths whose text depends on map
// order or on another package.
func TestValidateMessagesComputed(t *testing.T) {
	c := validBase()
	c.API.Keys = map[string]string{"alice": strings.Repeat("k", 24), "bob": strings.Repeat("k", 24)}
	err := c.Validate()
	require.Error(t, err)
	require.Contains(t, []string{
		`api.keys: "alice" and "bob" have the same key`,
		`api.keys: "bob" and "alice" have the same key`,
	}, err.Error())

	c = validBase()
	c.API.Keys = map[string]string{"alice": strings.Repeat("k", 24)}
	c.API.KeyScopes = map[string][]string{"alice": {"nonsense"}}
	err = c.Validate()
	require.Error(t, err)
	require.True(t, strings.HasPrefix(err.Error(), `api.key_scopes: "alice": `), err.Error())
}

// TestValidateCheckOrder pins the order of the checks: with a case and the
// one after it both broken, Validate reports the earlier case.
func TestValidateCheckOrder(t *testing.T) {
	for i := 0; i+1 < len(validateCases); i++ {
		first, second := validateCases[i], validateCases[i+1]
		if first.want == "" || unpaired[first.name] {
			continue
		}
		t.Run(first.name+" before "+second.name, func(t *testing.T) {
			c := validBase()
			second.break_(c)
			first.break_(c)
			err := c.Validate()
			require.Error(t, err)
			require.Equal(t, first.want, err.Error())
		})
	}
}

var stateProofEmpty = stateproof.Selection{}

var observationEnabled = (observeconfig.Config{
	Enabled:       true,
	CheckpointDir: "/fake/observer",
	Database:      observeconfig.Resource{ID: strings.Repeat("11", 32), Series: strings.Repeat("22", 32), BudgetBytes: 1000},
	WAL:           observeconfig.Resource{ID: strings.Repeat("33", 32), Series: strings.Repeat("44", 32), BudgetBytes: 1000},
	Warn:          8000, Stop: 9000, Clear: 7000,
}).WithDefaults()

func errProof() string { return stateproof.ErrProof.Error() }
