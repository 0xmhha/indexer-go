package api

// Fakes and request helpers of the TestAssembly* tests, which pin how the
// single-chain server and the chain routes assemble their handlers.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	gqlgo "github.com/graphql-go/graphql"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

const asmKey = "assembly-key-0123456789abcdef"

// declaredStore marks the stores for which the test extension below adds a
// query, so that no other schema of this test binary changes.
type declaredStore interface{ assemblyDeclared() }

func init() {
	graphql.RegisterExtension("assembly-declared-test", func(e *graphql.Extension) {
		if _, ok := e.Storage().(declaredStore); !ok {
			return
		}
		e.AddQuery("assemblyDeclared", &gqlgo.Field{
			Type:    gqlgo.String,
			Resolve: func(gqlgo.ResolveParams) (interface{}, error) { return "declared", nil },
		})
	})
}

// asmStore is a store with a latest height and no data. Any other read
// panics on the nil embedded store.
type asmStore struct {
	port.QueryStore
	height uint64
}

func (*asmStore) ListABIs(context.Context) ([]common.Address, error) { return nil, nil }

func (*asmStore) GetBlockCount(context.Context) (uint64, error) { return 0, nil }

func (s *asmStore) GetLatestHeight(context.Context) (uint64, error) { return s.height, nil }
func (*asmStore) GetBlock(context.Context, uint64) (*model.Block, error) {
	return nil, port.ErrNotFound
}
func (*asmStore) GetBlocks(context.Context, uint64, uint64) ([]*model.Block, error) {
	return nil, nil
}

// The reads of the address overview.
func (*asmStore) GetAddressBalance(context.Context, common.Address, uint64) (*big.Int, error) {
	return big.NewInt(0), nil
}
func (*asmStore) GetTransactionsByAddress(context.Context, common.Address, port.Page) ([]common.Hash, string, error) {
	return nil, "", nil
}
func (*asmStore) GetTransactions(context.Context, []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	return nil, nil, nil
}
func (*asmStore) GetContractVerification(context.Context, common.Address) (*port.ContractVerification, error) {
	return nil, port.ErrNotFound
}
func (*asmStore) IsContractVerified(context.Context, common.Address) (bool, error) { return false, nil }
func (*asmStore) GetTokenMetadata(context.Context, common.Address) (*port.TokenMetadata, error) {
	return nil, port.ErrNotFound
}
func (*asmStore) GetAddressDelegationState(context.Context, common.Address) (*port.AddressDelegationState, error) {
	return nil, port.ErrNotFound
}
func (*asmStore) GetAddressSetCodeStats(context.Context, common.Address) (*port.AddressSetCodeStats, error) {
	return nil, port.ErrNotFound
}

type asmDeclaredStore struct{ asmStore }

func (*asmDeclaredStore) assemblyDeclared() {}

type asmLeaseKey struct{}

// asmReserving reserves a query reader and serves reads only with the
// lease's context.
type asmReserving struct {
	asmStore
	fail             atomic.Bool
	noLease          bool
	reserved, closed atomic.Int32
}

func (s *asmReserving) ReserveQueryReader(context.Context) (port.QueryReaderLease, error) {
	if s.fail.Load() {
		return nil, errors.New("no reader")
	}
	if s.noLease {
		return nil, nil
	}
	s.reserved.Add(1)
	return &asmLease{store: s}, nil
}

func (s *asmReserving) ReadSnapshot(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(asmLeaseKey{}) != s {
		return errors.New("read without the reserved reader")
	}
	return fn(ctx)
}

type asmLease struct {
	store *asmReserving
	once  sync.Once
}

func (l *asmLease) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, asmLeaseKey{}, l.store)
}
func (l *asmLease) Close() { l.once.Do(func() { l.store.closed.Add(1) }) }

// asmChains serves stores by chain id. A listed chain without a store is not
// running.
type asmChains struct {
	mu     sync.Mutex
	stores map[string]port.QueryStore
	buses  map[string]*events.EventBus
	listed []string
}

func newAsmChains(stores map[string]port.QueryStore) *asmChains {
	c := &asmChains{stores: stores, buses: map[string]*events.EventBus{}}
	for id := range stores {
		c.listed = append(c.listed, id)
	}
	return c
}

func (c *asmChains) set(id string, store port.QueryStore, bus *events.EventBus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stores[id], c.buses[id] = store, bus
}

func (c *asmChains) ChainStore(id string) (port.QueryStore, *events.EventBus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	store, ok := c.stores[id]
	return store, c.buses[id], ok
}

func (c *asmChains) ListChains() []*multichain.ChainInfo {
	out := make([]*multichain.ChainInfo, 0, len(c.listed))
	for _, id := range c.listed {
		out = append(out, &multichain.ChainInfo{ID: id})
	}
	return out
}

// asmNotifyingChains also gives chains their own notification services.
type asmNotifyingChains struct {
	*asmChains
	services map[string]notifications.Service
	streams  map[string]*notifications.Streams
}

func (c asmNotifyingChains) ChainNotifications(id string) (notifications.Service, *notifications.Streams, bool) {
	svc, ok := c.services[id]
	return svc, c.streams[id], ok
}

// asmNotifier lists one setting named after itself.
type asmNotifier struct {
	notifications.Service
	name string
}

func (n asmNotifier) ListSettings(context.Context, *notifications.SettingsFilter) ([]*notifications.NotificationSetting, error) {
	return []*notifications.NotificationSetting{{ID: n.name, Name: n.name, Type: notifications.NotificationTypeWebhook}}, nil
}

// asmRoutes replaces the registered routes, which are global, for one test.
func asmRoutes(t *testing.T, list ...Route) {
	t.Helper()
	routeMu.Lock()
	saved := routes
	routes = map[string]Route{}
	routeMu.Unlock()
	t.Cleanup(func() {
		routeMu.Lock()
		routes = saved
		routeMu.Unlock()
	})
	for _, r := range list {
		RegisterRoute(r)
	}
}

// asmEchoRoute answers with its pattern and the store's latest height, and
// counts how often it is built.
func asmEchoRoute(method, pattern string, built *atomic.Int32) Route {
	return Route{Method: method, Pattern: pattern, Handler: func(store port.QueryStore, _ *zap.Logger) http.Handler {
		if built != nil {
			built.Add(1)
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			height, err := store.GetLatestHeight(r.Context())
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_, _ = fmt.Fprintf(w, "route %s %d", pattern, height)
		})
	}}
}

func asmConfig(mutate ...func(*Config)) *Config {
	cfg := DefaultConfig()
	cfg.EnableRateLimit = false
	for _, m := range mutate {
		m(cfg)
	}
	return cfg
}

func asmServer(t *testing.T, cfg *Config, store port.QueryStore, opts *ServerOptions) *Server {
	t.Helper()
	s, err := NewServerWithOptions(cfg, zap.NewNop(), store, opts)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Stop(context.Background())) })
	return s
}

func asmBus(t *testing.T) *events.EventBus {
	t.Helper()
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)
	return bus
}

// asmDo serves one request through the router. headers are name, value pairs.
func asmDo(s *Server, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, req)
	return w
}

func asmGraphQL(s *Server, path, query string, headers ...string) string {
	return asmDo(s, http.MethodPost, path, fmt.Sprintf(`{"query":%q}`, query), headers...).Body.String()
}

func asmRPC(s *Server, path, method string, headers ...string) string {
	return asmDo(s, http.MethodPost, path,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":{}}`, method), headers...).Body.String()
}
