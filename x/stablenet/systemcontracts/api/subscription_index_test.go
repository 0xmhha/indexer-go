package api

import (
	"encoding/json"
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

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/events"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// TestSystemContractSubscriptionsAreDeliveredAsFiltered subscribes over the
// WebSocket with random contracts and event names and compares who receives
// each event, and in what order, with trying every filter in the order
// subscribed.
func TestSystemContractSubscriptionsAreDeliveredAsFiltered(t *testing.T) {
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

	contracts := []common.Address{{}, {0xaa}, {0xbb}, common.HexToAddress("0x52908400098527886E0F7030069857D2E4169EE7")}
	names := []sc.SystemContractEventType{sc.SystemContractEventMint, sc.SystemContractEventBurn}
	r := rand.New(rand.NewPCG(1, 2))
	var filters []*events.Filter
	subscribe := func(id string, variables map[string]interface{}) {
		require.NoError(t, ws.WriteJSON(map[string]interface{}{"id": id, "type": "subscribe",
			"payload": map[string]interface{}{"query": "subscription { systemContractEvents { contract } }", "variables": variables}}))
	}
	for i := range 40 {
		filter := map[string]interface{}{}
		if r.IntN(2) == 0 {
			address := contracts[r.IntN(len(contracts))].Hex()
			if r.IntN(2) == 0 {
				address = strings.ToLower(address)
			}
			filter["contract"] = address
		}
		var chosen []interface{}
		for range r.IntN(3) {
			chosen = append(chosen, string(names[r.IntN(len(names))]))
		}
		if chosen != nil {
			filter["eventTypes"] = chosen
		}
		built, err := buildSystemContractFilter(filter)
		require.NoError(t, err)
		filters = append(filters, built)
		subscribe(strconv.Itoa(i), map[string]interface{}{"filter": filter})
	}
	// Subscribed last and unfiltered: its message ends each event's.
	subscribe("last", nil)
	require.NoError(t, ws.WriteJSON(map[string]interface{}{"type": "ping"}))
	_, kind := read()
	require.Equal(t, "pong", kind)

	for range 100 {
		ev := &sc.SystemContractEvent{Contract: contracts[r.IntN(len(contracts))], EventName: names[r.IntN(len(names))]}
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
		require.Equal(t, want, got, "%s of %s", ev.EventName, ev.Contract)
	}
}
