package api

import (
	"encoding/json"
	"math/big"
	"math/rand/v2"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/features/dex"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// TestTradeSubscriptionsAreDeliveredAsFiltered subscribes over the
// WebSocket with random markets and compares who receives each trade, and in
// what order, with trying every filter in the order subscribed.
func TestTradeSubscriptionsAreDeliveredAsFiltered(t *testing.T) {
	bus := events.NewEventBus(1<<12, 1<<12)
	go bus.Run()
	defer bus.Stop()
	server := graphql.NewSubscriptionServer(bus, zap.NewNop(), false)
	defer server.Close()
	srv := httptest.NewServer(server)
	defer srv.Close()
	ws, _, err := (&websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}}).Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = ws.Close() }()
	require.NoError(t, ws.SetReadDeadline(time.Now().Add(20*time.Second)))
	read := func() (id, kind string) {
		var m struct {
			ID      string          `json:"id"`
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		require.NoError(t, ws.ReadJSON(&m))
		require.NotEqual(t, "error", m.Type, string(m.Payload))
		return m.ID, m.Type
	}

	markets := []common.Address{{}, {0xaa}, {0xbb}, common.HexToAddress("0x52908400098527886E0F7030069857D2E4169EE7")}
	r := rand.New(rand.NewPCG(1, 2))
	var filters []*events.Filter
	subscribe := func(id string, variables map[string]interface{}) {
		require.NoError(t, ws.WriteJSON(map[string]interface{}{"id": id, "type": "subscribe",
			"payload": map[string]interface{}{"query": "subscription { dexTrade { market } }", "variables": variables}}))
	}
	for i := range 40 {
		var chosen []interface{}
		for range r.IntN(3) {
			address := markets[r.IntN(len(markets))].Hex()
			if r.IntN(2) == 0 {
				address = strings.ToLower(address)
			}
			chosen = append(chosen, address)
		}
		variables := map[string]interface{}{"markets": chosen}
		filter, err := tradeFilter(variables)
		require.NoError(t, err)
		filters = append(filters, filter)
		subscribe(strconv.Itoa(i), variables)
	}
	// Subscribed last and unfiltered: its message ends each trade's.
	subscribe("last", nil)
	require.NoError(t, ws.WriteJSON(map[string]interface{}{"type": "ping"}))
	_, kind := read()
	require.Equal(t, "pong", kind)

	for range 100 {
		ev := &dex.TradeEvent{Removed: r.IntN(3) == 0, Trade: port.DexTrade{
			Market:     port.DexMarketKey{Address: markets[r.IntN(len(markets))]},
			BaseAmount: big.NewInt(1), QuoteAmount: big.NewInt(2), Price: big.NewInt(3),
		}}
		var want []string
		for i, filter := range filters {
			if filter == nil || filter.Match(ev) {
				want = append(want, strconv.Itoa(i))
			}
		}
		require.True(t, bus.Publish(ev))
		var got []string
		for id, _ := read(); id != "last"; id, _ = read() {
			got = append(got, id)
		}
		require.Equal(t, want, got, "trade of %s", ev.Trade.Market.Address)
	}
}
