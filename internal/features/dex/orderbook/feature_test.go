package orderbook

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/features/dex"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// blockRegistrar is a registrar that takes no services.
type blockRegistrar struct{ feature.Registrar }

func (blockRegistrar) Deps() feature.Deps { return feature.Deps{} }

func TestRegisterNeedsServiceRegistrar(t *testing.T) {
	err := orderbookFeature{}.Register(blockRegistrar{})
	assert.EqualError(t, err, "dex.orderbook: the registrar takes no services")
}

type failingList struct{ *memStore }

var errList = errors.New("list failed")

// reader makes a DEX store a port.Reader; only the DEX methods are called.
type reader struct {
	port.Reader
	failingList
	list bool // list no markets instead of failing
}

func (r reader) ListDexMarkets(ctx context.Context, p port.Page) ([]*port.DexMarket, string, error) {
	if r.list {
		return nil, "", nil
	}
	return r.failingList.ListDexMarkets(ctx, p)
}

func (failingList) ListDexMarkets(context.Context, port.Page) ([]*port.DexMarket, string, error) {
	return nil, "", errList
}

// TestRunner: the books exist only between a successful Start and Close. The
// package's goleak check covers the goroutines of both.
func TestRunner(t *testing.T) {
	ctx := context.Background()
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	defer bus.Stop()

	var nilRunner *Runner
	assert.Nil(t, nilRunner.Service())

	r := &Runner{}
	err := r.Start(ctx, feature.ServiceDeps{Events: bus})
	assert.EqualError(t, err, "dex.orderbook: storage does not support DEX indexing")
	assert.Nil(t, r.Service())

	err = r.Start(ctx, feature.ServiceDeps{Storage: reader{failingList: failingList{newMemStore()}}, Events: bus})
	require.ErrorIs(t, err, errList)
	assert.EqualError(t, err, "dex.orderbook: list DEX markets: list failed")
	assert.Nil(t, r.Service())
	require.Eventually(t, func() bool { return bus.SubscriberCount() == 0 }, time.Second, time.Millisecond, "a failed start stops following")
	r.Close()

	r = &Runner{settings: Settings{ReconcileInterval: "0"}}
	require.NoError(t, r.Start(ctx, feature.ServiceDeps{Storage: reader{failingList: failingList{newMemStore()}, list: true}, Events: bus}))
	assert.NotNil(t, r.Service())
	r.Close()
	assert.Nil(t, r.Service(), "a closed service keeps no books")
	require.Eventually(t, func() bool { return bus.SubscriberCount() == 0 }, time.Second, time.Millisecond)
}

// followStore publishes a market's event while the markets are listed, as a
// block committed during the load does, and lists none.
type followStore struct {
	port.Reader
	*memStore
	published func()
}

func (s followStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	return s.memStore.GetLatestHeight(ctx)
}

func (s followStore) ListDexMarkets(context.Context, port.Page) ([]*port.DexMarket, string, error) {
	s.published()
	return nil, "", nil
}

// TestRunnerFollowsBeforeLoading: a market registered while the books load is
// not lost.
func TestRunnerFollowsBeforeLoading(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	defer bus.Stop()
	seen := bus.Subscribe("test", []events.EventType{dex.EventTypeMarket}, nil, 4)
	require.NotNil(t, seen)

	key := port.DexMarketKey{Address: common.HexToAddress("0x01")}
	store := newMemStore()
	store.markets[key] = &port.DexMarket{Key: key, Venue: port.DexUniswapV2}
	other := port.DexMarketKey{Address: common.HexToAddress("0x02")}

	r := &Runner{settings: Settings{ReconcileInterval: "0"}}
	require.NoError(t, r.Start(context.Background(), feature.ServiceDeps{Events: bus,
		Storage: followStore{memStore: store, published: func() {
			// The second event's arrival says the first was delivered to
			// every subscriber there was.
			for _, k := range []port.DexMarketKey{key, other} {
				require.True(t, bus.Publish(&dex.MarketEvent{Market: k}))
				<-seen.Channel
			}
		}}}))
	defer r.Close()
	require.Eventually(t, func() bool { b, _ := r.Service().Book(key); return b != nil }, 5*time.Second, time.Millisecond)
}
