package config

import (
	"context"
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
// in the order Validate checks them. Cases named "execution ..." run on top of
// execSetup, "chain ..." and "role multichain" on top of multiSetup (setupFor).
// A case breaks only its own field, so TestValidateCheckOrder can apply two
// cases at once and see which message Validate reports first.
//
// want is the exact message. Where the text depends on map order or on
// another package, want is empty and matchers[name] accepts the message.
type validateCase struct {
	name   string
	break_ func(c *Config)
	want   string
}

var matchers = map[string]func(msg string) bool{
	"api key duplicate": func(msg string) bool {
		return msg == `api.keys: "alice" and "bob" have the same key` || msg == `api.keys: "bob" and "alice" have the same key`
	},
	"api key scope name": func(msg string) bool { return strings.HasPrefix(msg, `api.key_scopes: "alice": `) },
}

func validBase() *Config {
	c := NewConfig()
	c.RPC.Endpoint = "http://127.0.0.1:8545"
	c.Database.Path = "/fake/db"
	return c
}

const testIngressModule = "test.config-native"

func init() {
	ingress.Register(testIngressModule, ingress.Module{Profile: "evm", Validate: func(ingress.Config) error { return nil },
		Prepare: func(context.Context, ingress.Config, ingress.Dependencies) (ingress.Program, error) { return nil, nil }})
}

// execSetup makes the execution source valid without an ingress section.
func execSetup(c *Config) {
	f := executionConfigFixture()
	c.RPC.RateLimit = f.RPC.RateLimit
	c.Database.Driver = f.Database.Driver
	c.Database.Postgres = f.Database.Postgres
	c.Indexer.StatePrefetch = true
	c.Indexer.Finality = "head"
	c.Indexer.Confirmations = 0
	c.Source.Execution = f.Source.Execution
}

// multiSetup enables multichain mode with two valid chains. Chain cases break
// the last one, so a case that also needs an earlier chain (a duplicate id)
// still shares one chain with the other breaks.
func multiSetup(c *Config) {
	c.MultiChain.Enabled = true
	c.MultiChain.Chains = []ChainConfig{
		{ID: "c1", RPCEndpoint: "http://127.0.0.1:1"},
		{ID: "c2", RPCEndpoint: "http://127.0.0.1:2"},
	}
}

func setupFor(name string) func(c *Config) {
	switch {
	case strings.HasPrefix(name, "execution "):
		return execSetup
	case strings.HasPrefix(name, "chain "), name == "role multichain":
		return multiSetup
	}
	return func(*Config) {}
}

func execBroken(change func(c *Config)) func(c *Config) { return change }

func chainWith(change func(ch *ChainConfig)) func(c *Config) {
	return func(c *Config) { change(&c.MultiChain.Chains[len(c.MultiChain.Chains)-1]) }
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
	{"execution ingress start", execBroken(func(c *Config) {
		c.Source.Execution.Ingress = &ingress.Config{Module: testIngressModule, Window: "native-raw", Native: ingress.NativeConfig{Executable: "/app/import", DataDir: "/runtime/native/node"}}
		c.Indexer.StartHeight = c.Source.Execution.AnchorHeight + 2
	}), "source.execution.ingress start_height must equal the original anchor height + 1"},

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
		"multichain.chains[1]: invalid acquisition queue limits"},
	{"chain acquisition queue", chainWith(func(ch *ChainConfig) { ch.AcquisitionQueue = yes() }),
		"multichain.chains[1]: acquisition_queue requires state_prefetch"},
	{"chain node feed", chainWith(func(ch *ChainConfig) { ch.NodeFeedSocket = "relative.sock" }),
		"multichain.chains[1]: node_feed_socket requires an absolute path, full mode, acquisition_queue and state_prefetch"},
	{"chain id", chainWith(func(ch *ChainConfig) { ch.ID = "bad/id" }),
		`multichain.chains[1]: invalid id "bad/id": use letters, digits, '.', '_' and '-', starting with a letter or digit`},
	{"chain duplicate", chainWith(func(ch *ChainConfig) { ch.ID = "c1" }), `multichain.chains[1]: duplicate id "c1"`},
	{"chain rpc", chainWith(func(ch *ChainConfig) { ch.RPCEndpoint = "ftp://rpc.test" }),
		`multichain.chains[1] (c2): rpc_endpoint "ftp://rpc.test" is not an HTTP(S) URL`},
	{"chain ws", chainWith(func(ch *ChainConfig) { ch.WSEndpoint = "http://ws.test" }),
		`multichain.chains[1] (c2): ws_endpoint "http://ws.test" is not a WebSocket URL`},
	{"chain fallback", chainWith(func(ch *ChainConfig) { ch.FallbackEndpoints = []string{"ftp://fb.test"} }),
		`multichain.chains[1] (c2): fallback_endpoints: "ftp://fb.test" is not an HTTP(S) URL`},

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
	}, ""},
	{"api key auth", func(c *Config) { c.API.EnableKeyAuth = true }, "api.enable_api_key_auth needs api.keys"},
	{"api key scope label", func(c *Config) { c.API.KeyScopes = map[string][]string{"ghost": {"read"}} },
		`api.key_scopes: "ghost" has no key in api.keys`},
	{"api key scope name", func(c *Config) {
		c.API.Keys = map[string]string{"alice": strings.Repeat("k", 24)}
		c.API.KeyScopes = map[string][]string{"alice": {"nonsense"}}
	}, ""},
	{"api proxies", func(c *Config) { c.API.TrustedProxies = []string{"not-an-ip"} },
		`api.trusted_proxies: "not-an-ip" is neither an IP address nor a CIDR range`},
	{"api rate limit", func(c *Config) { c.API.RateLimit.Burst = 0 },
		"api.rate_limit.per_second and burst must be positive (or set api.rate_limit.enabled: false)"},
	{"api graphql", func(c *Config) { c.API.GraphQL.MaxDepth = -1 },
		"api.graphql.max_depth and max_complexity cannot be negative (0 turns a bound off)"},
	{"api graphql subscriptions", func(c *Config) { c.API.GraphQL.MaxSubscriptionConnections = -1 },
		"api.graphql.max_subscription_connections and max_subscriptions_per_connection cannot be negative (0 turns a limit off)"},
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
	{"role multichain", func(c *Config) { c.Node.Role = RoleIngest },
		"node.role ingest is not supported in multi-chain mode yet; use all"},
}

func TestValidateBaseIsValid(t *testing.T) {
	require.NoError(t, validBase().Validate())
	require.NoError(t, executionConfigFixture().Validate())
	c := validBase()
	execSetup(c)
	require.NoError(t, c.Validate())
	c = validBase()
	multiSetup(c)
	require.NoError(t, c.Validate())
}

// validateWith applies the setups of the cases, then the breaks of breaks in
// the order given (a later break wins where two set the same field), and
// returns Validate's error.
func validateWith(cases []validateCase, breaks ...validateCase) (*Config, error) {
	c := validBase()
	for _, tc := range cases {
		setupFor(tc.name)(c)
	}
	for _, tc := range breaks {
		tc.break_(c)
	}
	return c, c.Validate()
}

// accepts reports whether msg is the message the case expects.
func (tc validateCase) accepts(msg string) bool {
	if tc.want != "" {
		return msg == tc.want
	}
	return matchers[tc.name](msg)
}

// TestValidateMessages pins the exact error text of every Validate path.
func TestValidateMessages(t *testing.T) {
	for _, tc := range validateCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateWith([]validateCase{tc}, tc)
			require.Error(t, err)
			require.True(t, tc.accepts(err.Error()), "unexpected message: %s", err)
		})
	}
}

// pairExclusions lists the neighbouring cases whose breaks cannot both be
// present, with the reason. TestValidateCheckOrder requires every listed pair
// to be really unpairable (a reason starting with "semantic:" is a judgement
// the test cannot measure) and every other pair to be effective.
var pairExclusions = map[string]string{
	"rpc endpoint|chain queue limits":           "multichain mode drops the RPC endpoint requirement",
	"chain id|chain duplicate":                  "an id that fails the pattern is never recorded, so it cannot also repeat",
	"confirmations|finality":                    "both break indexer.finality",
	"atomic block|profile source":               "both report the same message",
	"pebble cache|postgres dsn":                 "one switch on database.driver",
	"postgres dsn|postgres conns":               "one switch on database.driver",
	"postgres conns|driver":                     "one switch on database.driver",
	"api key label|api key short":               "both break api.keys",
	"api key short|api key duplicate":           "both break api.keys",
	"api key duplicate|api key auth":            "semantic: the auth rule needs api.keys empty, which the duplicate break fills",
	"api key scope label|api key scope name":    "both break api.key_scopes",
	"role api pebble|role invalid":              "both break node.role",
	"role invalid|role multichain":              "both break node.role",
	"execution ingress|execution ingress start": "both break the ingress section; the start height rule needs a valid one",
}

// pairProblem returns why two neighbouring cases cannot pin their order, or
// an empty string when both errors are present at once.
func pairProblem(t *testing.T, first, second validateCase) string {
	t.Helper()
	both := []validateCase{first, second}
	if _, err := validateWith(both, first); err == nil || !first.accepts(err.Error()) {
		return "the first break is not reported next to the second case's setup"
	}
	if _, err := validateWith(both, second); err == nil || !second.accepts(err.Error()) {
		return "the second break is not reported next to the first case's setup"
	}
	if first.want != "" && first.want == second.want {
		return "both report the same message"
	}
	// Breaks that write the same field overwrite each other.
	base, _ := validateWith(both)
	touched := func(tc validateCase) map[string]bool {
		c := validBase()
		for _, o := range both {
			setupFor(o.name)(c)
		}
		tc.break_(c)
		paths := map[string]bool{}
		for _, line := range changedPaths(flattenConfig(t, base), flattenConfig(t, c)) {
			path, _, _ := strings.Cut(line, ": ")
			paths[path] = true
		}
		return paths
	}
	secondPaths := touched(second)
	for path := range touched(first) {
		if secondPaths[path] {
			return "both break " + path
		}
	}
	// The first break goes last, so the first message must still win.
	_, err := validateWith(both, second, first)
	if err == nil || !first.accepts(err.Error()) {
		return "the first message is not reported when both are broken"
	}
	return ""
}

// TestValidateCheckOrder pins the order of the checks. For each pair of
// neighbouring cases both breaks are applied and Validate must report the
// earlier case.
func TestValidateCheckOrder(t *testing.T) {
	effective := 0
	for i := 0; i+1 < len(validateCases); i++ {
		first, second := validateCases[i], validateCases[i+1]
		key := first.name + "|" + second.name
		problem := pairProblem(t, first, second)
		if reason, excluded := pairExclusions[key]; excluded {
			if !strings.HasPrefix(reason, "semantic:") {
				require.NotEmpty(t, problem, "%s is excluded (%s) but both errors can now be present; remove the exclusion", key, reason)
			}
			continue
		}
		effective++
		require.Empty(t, problem, "%s: fix the fixtures or list the pair in pairExclusions", key)
	}
	for key := range pairExclusions {
		found := false
		for i := 0; i+1 < len(validateCases); i++ {
			found = found || validateCases[i].name+"|"+validateCases[i+1].name == key
		}
		require.True(t, found, "pairExclusions names %s, which is not a neighbouring pair", key)
	}
	t.Logf("effective pairs: %d of %d", effective, len(validateCases)-1)
	require.Equal(t, len(validateCases)-1-len(pairExclusions), effective)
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
