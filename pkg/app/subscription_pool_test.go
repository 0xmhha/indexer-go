package app

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestSubscriptionRendersUseTheReservedReader: with every other connection of
// the PostgreSQL pool held by block transactions, the reads of subscriptions
// with payloadFormat "graphql" still answer, from the reader the API reserved.
// A read outside it would wait for the pool until the execution time limit.
func TestSubscriptionRendersUseTheReservedReader(t *testing.T) {
	if !testOnPostgres() {
		t.Skip("checks the PostgreSQL pool")
	}
	chain := testchain.BuildDefault().Chain
	srv := testchain.NewServer(chain)
	defer srv.Close()
	app, base := startAppWithAPI(t, srv, filepath.Join(t.TempDir(), "db"))
	defer app.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, chain.Head()))
	waitRelayed(t, app)

	// A block with a transaction.
	var block *events.BlockEvent
	var tx *events.TransactionEvent
	for height := uint64(1); height <= chain.Head() && tx == nil; height++ {
		b, err := app.storage.GetBlock(ctx, height)
		require.NoError(t, err)
		if len(b.Transactions) == 0 {
			continue
		}
		block = &events.BlockEvent{Number: b.Number, Hash: b.Hash, TxCount: len(b.Transactions)}
		tx = &events.TransactionEvent{Hash: b.Transactions[0].Hash, BlockHash: b.Hash, BlockNumber: b.Number,
			From: b.Transactions[0].From, Value: "0"}
	}
	require.NotNil(t, tx)
	require.NotEqual(t, common.Hash{}, tx.BlockHash)

	documents := []struct {
		kind, selection string
		query           string
	}{
		{kind: "newBlock", selection: `{ number size transactions { hash receipt { status } } }`,
			query: fmt.Sprintf(`{ o: blockByHash(hash: %q) %%s }`, block.Hash.Hex())},
		{kind: "newBlock", selection: `{ hash }`, query: fmt.Sprintf(`{ o: blockByHash(hash: %q) %%s }`, block.Hash.Hex())},
		{kind: "newTransaction", selection: `{ hash blockTimestamp receipt { status gasUsed } }`,
			query: fmt.Sprintf(`{ o: transaction(hash: %q) %%s }`, tx.Hash.Hex())},
		{kind: "newTransaction", selection: `{ hash nonce }`, query: fmt.Sprintf(`{ o: transaction(hash: %q) %%s }`, tx.Hash.Hex())},
	}
	want := make([]map[string]any, len(documents))
	conns := make([]*websocket.Conn, len(documents))
	header := http.Header{}
	header.Add("Sec-WebSocket-Protocol", "graphql-transport-ws")
	for i, d := range documents {
		want[i] = queryObject(t, base, fmt.Sprintf(d.query, d.selection))
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/graphql/ws", header)
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		conns[i] = conn
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(30*time.Second)))
		require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init", "payload": map[string]any{"payloadFormat": "graphql"}}))
		var message map[string]any
		require.NoError(t, conn.ReadJSON(&message))
		require.NoError(t, conn.WriteJSON(map[string]any{"id": "s", "type": "subscribe",
			"payload": map[string]any{"query": "subscription { " + d.kind + " " + d.selection + " }"}}))
		require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
		require.NoError(t, conn.ReadJSON(&message))
		require.Equal(t, "pong", message["type"], "%v", message)
	}

	// The pool has four connections and one is reserved for the API.
	for range 3 {
		held, blockTx, err := app.storage.(port.BlockTransactor).BeginBlock(ctx)
		require.NoError(t, err)
		require.NotNil(t, held)
		defer blockTx.Rollback()
	}
	require.True(t, app.eventBus.Publish(block))
	require.True(t, app.eventBus.Publish(tx))
	for i, d := range documents {
		var message struct {
			Type    string `json:"type"`
			Payload struct {
				Data   map[string]map[string]any `json:"data"`
				Errors []any                     `json:"errors"`
			} `json:"payload"`
		}
		require.NoError(t, conns[i].ReadJSON(&message))
		require.Equal(t, "next", message.Type)
		require.Empty(t, message.Payload.Errors, "%v", message.Payload.Errors)
		require.Equal(t, want[i], message.Payload.Data[d.kind])
	}
}
